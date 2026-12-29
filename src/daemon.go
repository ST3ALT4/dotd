package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	scanInterval = 2 * time.Second
	maxLogSize   = 1 << 20
)

type rotatingWriter struct {
	mu      sync.Mutex
	path    string
	maxSize int64
	file    *os.File
	size    int64
}

func newRotatingWriter(path string, maxSize int64) (*rotatingWriter, error) {
	f, sz, err := openAppend(path)
	if err != nil {
		return nil, err
	}
	return &rotatingWriter{path: path, maxSize: maxSize, file: f, size: sz}, nil
}

func openAppend(path string) (*os.File, int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size+int64(len(p)) > w.maxSize {
		_ = w.rotate()
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingWriter) rotate() error {
	_ = w.file.Close()
	backup := w.path + ".1"
	_ = os.Remove(backup)
	_ = os.Rename(w.path, backup)
	f, sz, err := openAppend(w.path)
	if err != nil {
		return err
	}
	w.file = f
	w.size = sz
	return nil
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Close()
}

func lockFilePath() string {
	name := fmt.Sprintf("dotd-%d.lock", os.Getuid())
	if privateDir := fmt.Sprintf("/run/user/%d", os.Getuid()); isDir(privateDir) {
		return filepath.Join(privateDir, name)
	}
	sharedDir := os.TempDir()
	return filepath.Join(sharedDir, name)
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func acquireLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("dotd is already running")
		}
		return nil, fmt.Errorf("acquiring lock: %w", err)
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return f, nil
}

func runningPID(path string) (int, bool) {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return 0, false
	}
	defer f.Close()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return 0, false
	}

	b, err := io.ReadAll(f)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || !processAlive(pid) {
		return 0, false
	}
	return pid, true
}

func logPath() (string, error) {
	dir, _, err := configPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "dotd.log"), nil
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

const envSetBySystemd = "JOURNAL_STREAM"

func underSystemd() bool {
	return os.Getenv(envSetBySystemd) != ""
}

func envNotUnderSystemd() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, envSetBySystemd+"=")
	})
}

func Run() error {
	lock, err := acquireLock(lockFilePath())
	if err != nil {
		return err
	}
	defer lock.Close()

	if underSystemd() {
		return watchDownloads()
	}

	lp, err := logPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
		return err
	}
	rw, err := newRotatingWriter(lp, maxLogSize)
	if err != nil {
		return fmt.Errorf("opening log: %w", err)
	}
	defer rw.Close()
	log.SetOutput(rw)

	err = watchDownloads()
	if err != nil {
		log.Printf("dotd failed: %v", err)
	}
	return err
}

func prepareFolders() (cfg *Config, root string, err error) {
	if cfg, err = InitConfig(); err != nil {
		return nil, "", err
	}
	if root, err = DownloadsDir(); err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, "", fmt.Errorf("creating %s: %w", root, err)
	}
	return cfg, root, nil
}

func watchDownloads() error {
	debug.SetGCPercent(20)

	cfg, root, err := prepareFolders()
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	reloadCh := make(chan os.Signal, 1)
	signal.Notify(reloadCh, syscall.SIGHUP)
	defer signal.Stop(reloadCh)

	log.Printf("dotd started (pid %d), watching %s", os.Getpid(), root)

	t := NewTracker(ctx, root, cfg)
	t.Poll()
	debug.FreeOSMemory()

	ticker := time.NewTicker(scanInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("dotd stopped")
			return nil
		case <-reloadCh:
			log.Println("reloading: scanning directory against config")
			t.Scan()
			debug.FreeOSMemory()
		case <-ticker.C:
			t.Poll()
		}
	}
}

func Start() error {
	if systemdActive() {
		return errors.New("already running under systemd (see: dotd status)")
	}
	if pid, ok := runningPID(lockFilePath()); ok {
		return fmt.Errorf("already running (pid %d)", pid)
	}
	cfg, root, err := prepareFolders()
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}

	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer devNull.Close()

	cmd := exec.Command(exe, "run")
	cmd.Env = envNotUnderSystemd()
	cmd.Stdout = devNull
	cmd.Stderr = devNull
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting daemon: %w", err)
	}
	_ = cmd.Process.Release()

	lp, _ := logPath()
	for i := 0; i < 60; i++ {
		if pid, ok := runningPID(lockFilePath()); ok {
			fmt.Printf("dotd started (pid %d), log: %s\n", pid, lp)
			warnIfBroken(cfg, root)
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("daemon exited immediately, check %s", lp)
}

func warnIfBroken(cfg *Config, root string) {
	if _, err := cfg.Load(root); err != nil {
		fmt.Printf("config error: %v\nno files will be moved until it is fixed\n", err)
	}
}

func Stop() error {
	if systemdActive() {
		if err := systemctl("stop", unitName); err != nil {
			return err
		}
		fmt.Println("dotd stopped (systemd)")
		return nil
	}

	pid, ok := runningPID(lockFilePath())
	if !ok {
		fmt.Println("dotd is not running")
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("signalling pid %d: %w", pid, err)
	}
	if err := waitForDaemonExit(lockFilePath()); err != nil {
		return err
	}
	fmt.Println("dotd stopped")
	return nil
}

func waitForDaemonExit(lockPath string) error {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("opening lock file: %w", err)
	}
	defer f.Close()

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("waiting for the daemon to exit: %w", err)
		}
	}
}

func Reload() error {
	pid, ok := runningPID(lockFilePath())
	if !ok {
		return errors.New("dotd is not running")
	}
	_, file, err := configPath()
	if err != nil {
		return err
	}
	root, err := DownloadsDir()
	if err != nil {
		return err
	}
	if _, err := NewConfigForPath(file).Load(root); err != nil {
		return fmt.Errorf("config error: %w", err)
	}
	if err := syscall.Kill(pid, syscall.SIGHUP); err != nil {
		return fmt.Errorf("signalling pid %d: %w", pid, err)
	}
	fmt.Printf("sent reload signal to dotd (pid %d)\n", pid)
	return nil
}

func showConfigError() {
	_, file, err := configPath()
	if err != nil {
		return
	}
	root, err := DownloadsDir()
	if err != nil {
		return
	}
	warnIfBroken(NewConfigForPath(file), root)
}

func Status() {
	if pid, ok := runningPID(lockFilePath()); ok {
		fmt.Printf("running (pid %d)\n", pid)
		showConfigError()
	} else {
		fmt.Println("not running")
	}
	if systemdAvailable() {
		if systemctl("is-enabled", "--quiet", unitName) == nil {
			fmt.Println("autostart: enabled (systemd user service)")
		} else {
			fmt.Println("autostart: not installed (run: dotd install)")
		}
	}
}
