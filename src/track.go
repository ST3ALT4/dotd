package src

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

var partialExts = map[string]bool{
	".crdownload": true,
	".part":       true,
	".download":   true,
	".opdownload": true,
	".partial":    true,
	".tmp":        true,
	".aria2":      true,
}

var companionExts = []string{".part", ".aria2"}

const tempCopyPrefix = ".dotd-copy-"

var errStillBeingWritten = errors.New("file is still being written")

func DownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home directory: %w", err)
	}
	return filepath.Join(home, "Downloads"), nil
}

const (
	minFileAge           = 5 * time.Second
	emptyFileWatchPeriod = time.Hour
)

type fileState struct {
	size    int64
	modNano int64
}

type Tracker struct {
	ctx               context.Context
	root              string
	cfg               *Config
	pending           map[string]fileState
	rootModAtLastScan time.Time
	dests             []string
	minAge            time.Duration
}

func NewTracker(ctx context.Context, root string, cfg *Config) *Tracker {
	return &Tracker{
		ctx:     ctx,
		root:    filepath.Clean(root),
		cfg:     cfg,
		pending: make(map[string]fileState),
		minAge:  minFileAge,
	}
}

func (t *Tracker) Poll() {
	rootInfo, err := os.Stat(t.root)
	if err != nil {
		log.Printf("poll: %v", err)
		return
	}

	rootMod := rootInfo.ModTime()
	rootUnchanged := rootMod.Equal(t.rootModAtLastScan)
	if rootUnchanged && len(t.pending) == 0 && !t.cfg.broken {
		return
	}
	t.rootModAtLastScan = rootMod
	t.Scan()
}

func (t *Tracker) Scan() {
	parsed, err := t.cfg.loadLogged(t.root)
	if err != nil {
		clear(t.pending)
		return
	}
	t.rememberDests(parsed.Folders.Destinations())

	seen := make(map[string]bool)
	t.scanDir(parsed, t.root, seen)
	for _, d := range t.dests {
		if resolvesInside(d, t.root) {
			t.scanDir(parsed, d, seen)
		}
	}

	for p := range t.pending {
		if !seen[p] {
			delete(t.pending, p)
		}
	}
}

func (t *Tracker) rememberDests(ds []string) {
	for _, d := range ds {
		if isWithin(d, t.root) && !slices.Contains(t.dests, d) {
			t.dests = append(t.dests, d)
		}
	}
}

func isWithin(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(rel)
}

func resolvesInside(path, parent string) bool {
	realPath, pathErr := filepath.EvalSymlinks(path)
	realParent, parentErr := filepath.EvalSymlinks(parent)
	return pathErr == nil && parentErr == nil && isWithin(realPath, realParent)
}

func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
}

func (t *Tracker) scanDir(parsed ParsedConfig, dir string, seen map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if dir == t.root || !errors.Is(err, fs.ErrNotExist) {
			log.Printf("scan %s: %v", dir, err)
		}
		return
	}

	alreadyInPlace := make(map[string]bool)
	for _, e := range entries {
		if t.ctx.Err() != nil {
			return
		}
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}

		if partialExts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		loc, ok := parsed.Folders.TargetFor(name)
		if !ok {
			continue
		}
		inPlace, checked := alreadyInPlace[loc]
		if !checked {
			inPlace = sameDir(loc, dir)
			alreadyInPlace[loc] = inPlace
		}
		if inPlace || isDuplicateInPlace(parsed, name, dir) {
			continue
		}

		info, err := e.Info()
		if err != nil {
			continue
		}

		path := filepath.Join(dir, name)
		if hasDownloadCompanion(path) {
			continue
		}
		isEmpty := info.Size() == 0
		if isEmpty && !isYoungerThan(info, emptyFileWatchPeriod) {
			continue
		}
		seen[path] = true
		cur := fileState{size: info.Size(), modNano: info.ModTime().UnixNano()}

		if prev, ok := t.pending[path]; !ok || prev != cur {
			t.pending[path] = cur
			continue
		}
		if isEmpty || isYoungerThan(info, t.minAge) {
			continue
		}

		dest, err := t.move(path, loc, parsed.DuplicateNameFor(name))
		if errors.Is(err, errStillBeingWritten) {
			continue
		}
		if err != nil {
			log.Printf("move %s: %v", path, err)
			delete(t.pending, path)
			continue
		}
		log.Printf("moved %s -> %s", path, dest)
		delete(t.pending, path)
		delete(seen, path)
	}
}

func isDuplicateInPlace(parsed ParsedConfig, name, dir string) bool {
	return slices.ContainsFunc(parsed.TargetsOfOriginal(name), func(target string) bool {
		return sameDir(target, dir)
	})
}

func hasDownloadCompanion(path string) bool {
	return slices.ContainsFunc(companionExts, func(ext string) bool {
		_, err := os.Lstat(path + ext)
		return err == nil
	})
}

func isYoungerThan(info fs.FileInfo, limit time.Duration) bool {
	age := time.Since(info.ModTime())
	return age >= 0 && age < limit
}

func (t *Tracker) move(src, dir, template string) (string, error) {
	if err := t.createDirUnlessDriveMissing(dir); err != nil {
		return "", err
	}
	name := filepath.Base(src)
	dest, err := renameWithoutReplacing(src, dir, name, template)
	if errors.Is(err, syscall.EXDEV) {
		return t.moveAcrossFilesystems(src, dir, name, template)
	}
	return dest, err
}

func (t *Tracker) createDirUnlessDriveMissing(dir string) error {
	home, err := os.UserHomeDir()
	if isWithin(dir, t.root) || (err == nil && isWithin(dir, home)) {
		return os.MkdirAll(dir, 0o755)
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

func renameWithoutReplacing(src, dir, name, template string) (string, error) {
	for {
		dest := uniquePath(dir, name, template)
		claim, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		claim.Close()
		if err := os.Rename(src, dest); err != nil {
			_ = os.Remove(dest)
			return "", err
		}
		return dest, nil
	}
}

func (t *Tracker) moveAcrossFilesystems(src, dir, name, template string) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	original, err := in.Stat()
	if err != nil {
		return "", err
	}
	if isOpenForWriting(in) {
		return "", errStillBeingWritten
	}

	removeAbandonedCopies(dir)
	tmp, err := copyToTemp(t.ctx, in, original, dir)
	if err != nil {
		return "", err
	}
	dest, err := renameWithoutReplacing(tmp, dir, name, template)
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	syncDir(dir)
	if err := removeIfUnchanged(src, in, original); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	return dest, nil
}

func removeAbandonedCopies(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), tempCopyPrefix) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if err := os.Remove(path); err != nil {
			log.Printf("removing abandoned copy: %v", err)
			continue
		}
		log.Printf("removed abandoned copy %s", path)
	}
}

func removeIfUnchanged(src string, opened *os.File, original fs.FileInfo) error {
	current, err := os.Lstat(src)
	if err != nil {
		return err
	}
	unchanged := os.SameFile(original, current) &&
		original.Size() == current.Size() &&
		original.ModTime().Equal(current.ModTime())
	if !unchanged || isOpenForWriting(opened) {
		return errStillBeingWritten
	}
	return os.Remove(src)
}

func isOpenForWriting(f *os.File) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_SETLEASE, syscall.F_RDLCK)
	if errno == 0 {
		_, _, _ = syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_SETLEASE, syscall.F_UNLCK)
	}
	return errno == syscall.EAGAIN
}

func copyToTemp(ctx context.Context, in io.Reader, original fs.FileInfo, dir string) (tmpPath string, err error) {
	tmp, err := os.CreateTemp(dir, tempCopyPrefix+"*")
	if err != nil {
		return "", err
	}
	defer func() {
		tmp.Close()
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()

	if _, err := io.Copy(tmp, cancellableReader{ctx, in}); err != nil {
		return "", err
	}
	_ = tmp.Chmod(original.Mode().Perm())
	_ = os.Chtimes(tmp.Name(), time.Time{}, original.ModTime())

	if err := tmp.Sync(); err != nil {
		return "", err
	}
	return tmp.Name(), tmp.Close()
}

type cancellableReader struct {
	ctx context.Context
	r   io.Reader
}

func (c cancellableReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}
