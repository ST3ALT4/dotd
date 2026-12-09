package src

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	appDirName     = "dotd"
	configFileName = "dotd.conf"
)

// FileConfig maps a file extension to the folder (relative to the root)
// where files with that extension should be placed.
type FileConfig struct {
	Extension string
	Location  string
}

// Config holds the path to dotd.conf and evaluates rules lazily from disk
// so idle memory usage stays minimal.
type Config struct {
	path string
}

// NewConfigForPath returns a Config backed by the given file path.
func NewConfigForPath(path string) *Config {
	return &Config{path: path}
}

// defaultConf is the config written on first run. It is the single source of
// truth for the default rules: DefaultEntries parses it with the same parser
// the daemon uses on the user's file.
const defaultConf = `# dotd configuration.
#
# Nested folders: a key with no value is a folder, a key followed by a list of
# extensions is a leaf. Files with those extensions go to the folder formed by
# the keys above them, e.g. images/jpg. Use spaces (not tabs) to indent.
# A line like ".pdf = docs/pdf" also works. The first matching rule wins.
docs:
  pdf: .pdf
  word: .doc .docx .odt .rtf
  excel: .xls .xlsx .ods .csv
  presentations: .ppt .pptx .odp .key
  text: .txt .log
  markdown: .md
  ebooks: .epub .mobi .azw3
images:
  png: .png
  jpg: .jpg .jpeg
  gif: .gif
  svg: .svg
  webp: .webp
  heic: .heic .heif
  other: .bmp .tif .tiff .ico
audio:
  mp3: .mp3
  lossless: .flac .wav .aiff
  other: .m4a .aac .ogg .opus .wma
video:
  mp4: .mp4 .m4v .mov
  mkv: .mkv
  other: .webm .avi .wmv .flv
archives:
  zip: .zip
  tar: .tar .tgz .gz .bz2 .xz .zst
  7z: .7z .rar
installers:
  linux: .deb .rpm .appimage
  windows: .exe .msi
  macos: .dmg .pkg
  android: .apk
  disk-images: .iso .img
web:
  html: .html
  css: .css
  javascript: .js
code:
  python: .ipynb
`

// DefaultEntries returns the built-in extension-to-folder rules, parsed from
// the default config text.
func DefaultEntries() []FileConfig {
	var out []FileConfig
	_ = walkReader(strings.NewReader(defaultConf), func(ext, loc string) bool {
		out = append(out, FileConfig{Extension: ext, Location: loc})
		return true
	})
	return out
}

// configPath returns ~/.config/dotd/dotd.conf, expanded properly.
func configPath() (dir string, file string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("finding home directory: %w", err)
	}
	dir = filepath.Join(home, ".config", appDirName)
	return dir, filepath.Join(dir, configFileName), nil
}

// writeDefaultConfig writes the default config text to path.
func writeDefaultConfig(path string) error {
	if err := os.WriteFile(path, []byte(defaultConf), 0o644); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}

// validateLocation cleans loc and checks it is a relative path inside the root.
func validateLocation(loc string) (string, error) {
	loc = filepath.Clean(strings.TrimSpace(loc))
	if loc == "." || filepath.IsAbs(loc) || loc == ".." ||
		strings.HasPrefix(loc, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid location %q (must be a relative path inside the root)", loc)
	}
	return loc, nil
}

// normalizeExt lowercases ext and ensures a leading dot. It returns "" for an
// empty extension.
func normalizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || ext == "." {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	return ext
}

// parseLine parses a legacy "ext = location" line.
func parseLine(line string) (string, string, error) {
	extRaw, locRaw, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", fmt.Errorf("expected 'extension = location', got %q", line)
	}
	ext := normalizeExt(extRaw)
	if ext == "" {
		return "", "", errors.New("empty extension")
	}
	loc, err := validateLocation(locRaw)
	if err != nil {
		return "", "", fmt.Errorf("extension %q: %w", ext, err)
	}
	return ext, loc, nil
}

// stripComment removes a "#" comment: a "#" at the start of the line or
// preceded by a space.
func stripComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ') {
			return s[:i]
		}
	}
	return s
}

// frame is one open key while walking the nested config.
type frame struct {
	indent int
	path   string // full cleaned folder path down to this key
	skip   bool   // invalid key, or under a leaf/invalid key: ignore the subtree
}

// walkReader streams config text and calls fn for every (extension, folder)
// rule in file order until fn returns false. It understands the nested
// format and legacy "ext = folder" lines. Memory use is O(nesting depth).
func walkReader(r io.Reader, fn func(ext, loc string) bool) error {
	var stack []frame
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		raw := stripComment(sc.Text())
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		if strings.HasPrefix(raw[indent:], "\t") {
			continue // tabs are not allowed for indentation
		}

		// Legacy flat rule.
		if strings.Contains(line, "=") {
			if ext, loc, err := parseLine(line); err == nil && !fn(ext, loc) {
				return nil
			}
			continue
		}

		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)

		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}

		f := frame{indent: indent}
		path := key
		if n := len(stack); n > 0 {
			f.skip = stack[n-1].skip
			path = stack[n-1].path + "/" + key
		}
		if key == "" {
			f.skip = true
		}
		if !f.skip {
			if loc, err := validateLocation(path); err == nil {
				f.path = loc
			} else {
				f.skip = true
			}
		}

		if val == "" {
			stack = append(stack, f) // folder: children nest under it
			continue
		}
		// Leaf: its extensions go to f.path. Children of a leaf are ignored.
		leaf := f
		leaf.skip = true
		stack = append(stack, leaf)
		if f.skip {
			continue
		}
		exts := strings.FieldsFunc(val, func(r rune) bool {
			return r == ' ' || r == ',' || r == '[' || r == ']'
		})
		for _, e := range exts {
			if ext := normalizeExt(e); ext != "" && !fn(ext, f.path) {
				return nil
			}
		}
	}
	return sc.Err()
}

// walkConf streams the config file at c.path through walkReader.
func (c *Config) walkConf(fn func(ext, loc string) bool) error {
	f, err := os.Open(c.path)
	if err != nil {
		return err
	}
	defer f.Close()
	return walkReader(f, fn)
}

// LocationFor lazily streams dotd.conf for the destination folder matching
// ext (first match wins), keeping only O(nesting depth) state in memory.
func (c *Config) LocationFor(ext string) (string, bool) {
	ext = normalizeExt(ext)
	if ext == "" {
		return "", false
	}
	var found string
	var ok bool
	if err := c.walkConf(func(e, loc string) bool {
		if e == ext {
			found, ok = loc, true
			return false
		}
		return true
	}); err != nil {
		return "", false
	}
	return found, ok
}

// Destinations returns the distinct destination folders named in dotd.conf,
// in first-seen order. It streams the file once and keeps only the folder
// names, not the rule set.
func (c *Config) Destinations() []string {
	var dests []string
	seen := make(map[string]bool)
	_ = c.walkConf(func(_, loc string) bool {
		if !seen[loc] {
			seen[loc] = true
			dests = append(dests, loc)
		}
		return true
	})
	return dests
}

// InitConfig ensures ~/.config/dotd/dotd.conf exists (creating it with defaults
// if missing) and returns a lazy Config handle.
func InitConfig() (*Config, error) {
	dir, file, err := configPath()
	if err != nil {
		return nil, err
	}

	if _, err := os.Stat(file); err == nil {
		return &Config{path: file}, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading %s: %w", file, err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := writeDefaultConfig(file); err != nil {
		return nil, err
	}
	fmt.Println("Created default config at", file)
	return &Config{path: file}, nil
}
