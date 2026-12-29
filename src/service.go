package src

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
)

const unitName = "dotd.service"

func systemdAvailable() bool {
	_, err := exec.LookPath("systemctl")
	return err == nil
}

func systemctl(args ...string) error {
	cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

func systemdActive() bool {
	return systemdAvailable() && systemctl("is-active", "--quiet", unitName) == nil
}

func unitPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user", unitName), nil
}

func unitFile(exe string) string {
	return fmt.Sprintf(`[Unit]
Description=dotd - Downloads organizer

[Service]
Type=simple
ExecStart=%s run
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
`, systemdQuote(exe))
}

func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	return `"` + r.Replace(s) + `"`
}

func stopManuallyStartedDaemon() error {
	if systemdActive() {
		return nil
	}
	if _, running := runningPID(lockFilePath()); !running {
		return nil
	}
	return Stop()
}

func Install() error {
	if !systemdAvailable() {
		return errors.New("systemctl not found: autostart needs a systemd-based Linux")
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if strings.Contains(exe, "go-build") || strings.HasPrefix(exe, os.TempDir()) {
		return errors.New("this looks like a `go run` binary; build a permanent one first:\n" +
			"  go build -o ~/.local/bin/dotd . && ~/.local/bin/dotd install")
	}

	if err := stopManuallyStartedDaemon(); err != nil {
		return err
	}

	unit := unitFile(exe)

	up, err := unitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(up), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(up, []byte(unit), 0o644); err != nil {
		return err
	}

	if err := enableAndRestart(); err != nil {
		return err
	}
	fmt.Println("installed and started:", up)

	if u, err := user.Current(); err == nil {
		if out, err := exec.Command("loginctl", "enable-linger", u.Username).CombinedOutput(); err != nil {
			fmt.Printf("note: could not enable lingering (%s)\n"+
				"      run `sudo loginctl enable-linger %s` to start at boot before you log in\n",
				strings.TrimSpace(string(out)), u.Username)
		}
	}
	return nil
}

func enableAndRestart() error {
	for _, args := range [][]string{
		{"daemon-reload"},
		{"enable", unitName},
		{"restart", unitName},
	} {
		if err := systemctl(args...); err != nil {
			return fmt.Errorf("systemctl %s: %w", args[0], err)
		}
	}
	return nil
}

func Uninstall() error {
	if !systemdAvailable() {
		return errors.New("systemctl not found")
	}
	up, err := unitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(up); errors.Is(err, os.ErrNotExist) {
		fmt.Println("autostart is not installed")
		return nil
	}

	if err := systemctl("disable", "--now", unitName); err != nil {
		return fmt.Errorf("stopping the service: %w", err)
	}
	if err := os.Remove(up); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	fmt.Println("autostart removed")

	if u, err := user.Current(); err == nil && isLingering(u.Username) {
		fmt.Printf("note: your user services still start at boot before you log in\n"+
			"      if nothing else needs that, run `loginctl disable-linger %s`\n", u.Username)
	}
	return nil
}

func isLingering(username string) bool {
	_, err := os.Stat(filepath.Join("/var/lib/systemd/linger", username))
	return err == nil
}
