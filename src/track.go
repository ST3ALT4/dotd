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
}

func DownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home directory: %w", err)
	}
	return filepath.Join(home, "Downloads"), nil
}

const minFileAge = 5 * time.Second

type fileState struct {
	size    int64
	modNano int64
}

type Tracker struct {
	ctx            context.Context
	root           string
	cfg            *Config
	pending        map[string]fileState
	modsAtLastScan map[string]time.Time
	dests          []string
	minAge         time.Duration
}

func NewTracker(ctx context.Context, root string, cfg *Config) *Tracker {
	return &Tracker{
		ctx:            ctx,
		root:           filepath.Clean(root),
		cfg:            cfg,
		pending:        make(map[string]fileState),
		modsAtLastScan: make(map[string]time.Time),
		minAge:         minFileAge,
	}
}

func (t *Tracker) Poll() {
	rootInfo, err := os.Stat(t.root)
	if err != nil {
		log.Printf("poll: %v", err)
		return
	}
	cur := make(map[string]time.Time, len(t.dests)+1)
	cur[t.root] = rootInfo.ModTime()
	for _, d := range t.dests {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			cur[d] = info.ModTime()
		}
	}
	if len(t.pending) == 0 && !t.cfg.broken && sameMods(cur, t.modsAtLastScan) {
		return
	}
	t.modsAtLastScan = cur
	t.Scan()
}

func sameMods(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !v.Equal(w) {
			return false
		}
	}
	return true
}

func (t *Tracker) Scan() {
	rules, err := t.cfg.loadLogged(t.root)
	if err != nil {
		clear(t.pending)
		return
	}
	t.rememberDests(rules.Destinations())

	seen := make(map[string]bool)
	t.scanDir(rules, t.root, seen)
	for _, d := range t.dests {
		t.scanDir(rules, d, seen)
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

func sameDir(a, b string) bool {
	if a == b {
		return true
	}
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
}

func (t *Tracker) scanDir(rules Rules, dir string, seen map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if dir == t.root || !errors.Is(err, fs.ErrNotExist) {
			log.Printf("scan %s: %v", dir, err)
		}
		return
	}

	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}

		if partialExts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		loc, ok := rules.LocationFor(name)
		if !ok || sameDir(loc, dir) {
			continue
		}

		info, err := e.Info()
		if err != nil {
			continue
		}

		path := filepath.Join(dir, name)
		seen[path] = true
		cur := fileState{size: info.Size(), modNano: info.ModTime().UnixNano()}

		if prev, ok := t.pending[path]; !ok || prev != cur {
			t.pending[path] = cur
			continue
		}
		if age := time.Since(info.ModTime()); age >= 0 && age < t.minAge {
			continue
		}

		dest, err := t.move(path, loc)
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

func (t *Tracker) move(src, dir string) (string, error) {
	if err := t.createDirUnlessDriveMissing(dir); err != nil {
		return "", err
	}
	name := filepath.Base(src)
	dest, err := renameWithoutReplacing(src, dir, name)
	if errors.Is(err, syscall.EXDEV) {
		return t.moveAcrossFilesystems(src, dir, name)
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

func renameWithoutReplacing(src, dir, name string) (string, error) {
	for {
		dest := uniquePath(dir, name)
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

func (t *Tracker) moveAcrossFilesystems(src, dir, name string) (string, error) {
	tmp, err := copyToTemp(t.ctx, src, dir)
	if err != nil {
		return "", err
	}
	dest, err := renameWithoutReplacing(tmp, dir, name)
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	syncDir(dir)
	if err := os.Remove(src); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	return dest, nil
}

func copyToTemp(ctx context.Context, src, dir string) (tmpPath string, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	before, err := in.Stat()
	if err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(dir, ".dotd-*")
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
	after, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", errors.New("file changed while it was being copied")
	}

	_ = tmp.Chmod(before.Mode().Perm())
	_ = os.Chtimes(tmp.Name(), time.Time{}, before.ModTime())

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

func uniquePath(dir, name string) string {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	dest := filepath.Join(dir, name)
	for i := 1; ; i++ {
		if _, err := os.Lstat(dest); errors.Is(err, fs.ErrNotExist) {
			return dest
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}
