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
	"time"
)

// Extensions browsers use for unfinished downloads. These are never moved.
var partialExts = map[string]bool{
	".crdownload": true, // Chrome / Edge
	".part":       true, // Firefox
	".download":   true, // Safari
	".opdownload": true, // Opera
	".partial":    true,
	".tmp":        true,
}

// DownloadsDir returns ~/Downloads.
func DownloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home directory: %w", err)
	}
	return filepath.Join(home, "Downloads"), nil
}

type fileState struct {
	size    int64
	modNano int64
}

// Tracker organises the top level of root, and the destination folders named
// in the config, according to cfg.
type Tracker struct {
	root    string
	cfg     *Config
	pending map[string]fileState // files seen once, waiting to be stable
	mods    map[string]time.Time // mtimes of root and destination dirs at the last scan
	dests   []string             // destination folders (relative to root) from the config
}

// NewTracker creates a Tracker that watches root and classifies files per cfg.
func NewTracker(root string, cfg *Config) *Tracker {
	return &Tracker{
		root:    root,
		cfg:     cfg,
		pending: make(map[string]fileState),
		mods:    make(map[string]time.Time),
	}
}

// Poll is called on every tick. It costs one stat() per watched directory
// (the root plus each destination folder) and only runs a full Scan when one
// of their mtimes changed (a file was added, removed or renamed) or when
// files are still waiting to become stable.
func (t *Tracker) Poll() {
	rootInfo, err := os.Stat(t.root)
	if err != nil {
		log.Printf("poll: %v", err)
		return
	}
	// Read mtimes *before* scanning: a change that lands mid-scan makes the
	// next Poll see a different value and scan again.
	cur := make(map[string]time.Time, len(t.dests)+1)
	cur[t.root] = rootInfo.ModTime()
	for _, d := range t.dests {
		p := filepath.Join(t.root, d)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			cur[p] = info.ModTime()
		}
	}
	if len(t.pending) == 0 && sameMods(cur, t.mods) {
		return
	}
	t.mods = cur
	t.Scan()
}

// sameMods reports whether two directory-mtime snapshots are identical.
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

// Scan looks at the top level of root and at each destination folder once.
// A file is only moved when its size and mtime are unchanged between two
// consecutive scans, so files that are still being written are left alone.
// In the root any file with a rule is moved; inside a destination folder a
// file is moved only if its extension now maps to a different folder.
func (t *Tracker) Scan() {
	t.addDests(t.cfg.Destinations())

	seen := make(map[string]bool)
	t.scanDir(t.root, "", seen)
	for _, d := range t.dests {
		t.scanDir(filepath.Join(t.root, d), d, seen)
	}

	// forget files that disappeared
	for p := range t.pending {
		if !seen[p] {
			delete(t.pending, p)
		}
	}
}

// addDests merges ds into t.dests. Folders dropped from the config are kept
// until restart, so files left in them are still moved to their new rule
// folder after a config edit and reload.
func (t *Tracker) addDests(ds []string) {
	for _, d := range ds {
		if !slices.Contains(t.dests, d) {
			t.dests = append(t.dests, d)
		}
	}
}

// scanDir handles the direct children of dir. home is dir's path relative to
// root when dir is a destination folder, or "" for the root itself; files
// whose rule points at home are already in the right place and are skipped.
func (t *Tracker) scanDir(dir, home string, seen map[string]bool) {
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
			continue // skip dirs, symlinks, hidden files
		}

		ext := strings.ToLower(filepath.Ext(name))
		if partialExts[ext] {
			continue
		}
		loc, ok := t.cfg.LocationFor(ext)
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
			continue // new or still changing: check again next scan
		}

		dest, err := t.move(path, filepath.Join(t.root, loc))
		if err != nil {
			log.Printf("move %s: %v", path, err)
			delete(t.pending, path) // retried on the next directory change
			continue
		}
		log.Printf("moved %s -> %s", path, dest)
		delete(t.pending, path)
		delete(seen, path)
	}
}

// move renames src into dir, adding " (1)", " (2)"... on name collisions.
func (t *Tracker) move(src, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dest := uniquePath(dir, filepath.Base(src))
	if err := os.Rename(src, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// uniquePath returns a path inside dir for a file named name that does not
// already exist. On collision, it appends " (1)", " (2)", … before the
// extension until a free slot is found. Uses Lstat so symlinks are treated
// as occupied, matching the behaviour of most file managers.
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

// UniquePath is the exported version of uniquePath for use in tests and
// other packages that need collision-free file naming.
func UniquePath(dir, name string) string {
	return uniquePath(dir, name)
}
