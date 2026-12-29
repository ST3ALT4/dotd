package src

import (
	"errors"
	"fmt"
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
	root           string
	cfg            *Config
	pending        map[string]fileState
	modsAtLastScan map[string]time.Time
	dests          []string
	minAge         time.Duration
}

func NewTracker(root string, cfg *Config) *Tracker {
	return &Tracker{
		root:           root,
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
		p := filepath.Join(t.root, d)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			cur[p] = info.ModTime()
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
	rules, err := t.cfg.loadLogged()
	if err != nil {
		clear(t.pending)
		return
	}
	t.rememberDests(rules.Destinations())

	seen := make(map[string]bool)
	t.scanDir(rules, t.root, "", seen)
	for _, d := range t.dests {
		t.scanDir(rules, filepath.Join(t.root, d), d, seen)
	}

	for p := range t.pending {
		if !seen[p] {
			delete(t.pending, p)
		}
	}
}

func (t *Tracker) rememberDests(ds []string) {
	for _, d := range ds {
		if !slices.Contains(t.dests, d) {
			t.dests = append(t.dests, d)
		}
	}
}

func (t *Tracker) scanDir(rules Rules, dir, home string, seen map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if home == "" || !errors.Is(err, fs.ErrNotExist) {
			log.Printf("scan %s: %v", dir, err)
		}
		return
	}

	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}

		ext := strings.ToLower(filepath.Ext(name))
		if partialExts[ext] {
			continue
		}
		loc, ok := rules.LocationFor(ext)
		if !ok || (home != "" && loc == home) {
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

		dest, err := t.move(path, filepath.Join(t.root, loc))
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
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for {
		dest := uniquePath(dir, filepath.Base(src))
		err := os.Link(src, dest)
		switch {
		case err == nil:
			if err := os.Remove(src); err != nil {
				_ = os.Remove(dest)
				return "", err
			}
			return dest, nil
		case errors.Is(err, fs.ErrExist):
			continue
		case errors.Is(err, syscall.EXDEV):
			return "", err
		default:
			return dest, os.Rename(src, dest)
		}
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
