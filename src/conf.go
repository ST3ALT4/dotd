package src

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const (
	appDirName     = "dotd"
	configFileName = "dotd.conf"
)

type fileConfig struct {
	Extension string
	Location  string
}

type Config struct {
	path   string
	broken bool
}

func NewConfigForPath(path string) *Config {
	return &Config{path: path}
}

const defaultConf = `# dotd configuration.
#
# Nested folders: a key with no value is a folder, a key followed by a list of
# extensions is a leaf. Files with those extensions go to the folder formed by
# the keys above them, e.g. images/jpg. Use spaces (not tabs) to indent.
# The first matching rule wins.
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

func defaultEntries() []fileConfig {
	var out []fileConfig
	_ = walkReader(strings.NewReader(defaultConf), func(ext, loc string) bool {
		out = append(out, fileConfig{Extension: ext, Location: loc})
		return true
	})
	return out
}

func configPath() (dir string, file string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("finding home directory: %w", err)
	}
	dir = filepath.Join(home, ".config", appDirName)
	return dir, filepath.Join(dir, configFileName), nil
}

func writeDefaultConfig(path string) error {
	if err := os.WriteFile(path, []byte(defaultConf), 0o644); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}

func validateLocation(loc string) (string, error) {
	loc = filepath.Clean(strings.TrimSpace(loc))
	if loc == "." || filepath.IsAbs(loc) || loc == ".." ||
		strings.HasPrefix(loc, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid location %q (must be a relative path inside the root)", loc)
	}
	return loc, nil
}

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

func stripComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] == ' ') {
			return s[:i]
		}
	}
	return s
}

type frame struct {
	indent int
	path   string
	skip   bool
}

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
			stack = append(stack, f)
			continue
		}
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

func (c *Config) walkConf(fn func(ext, loc string) bool) error {
	err := c.walk(fn)
	if err != nil && !c.broken {
		log.Printf("config %s: %v (no files will be moved until it is readable)", c.path, err)
	} else if err == nil && c.broken {
		log.Printf("config %s: readable again", c.path)
	}
	c.broken = err != nil
	return err
}

func (c *Config) walk(fn func(ext, loc string) bool) error {
	f, err := os.Open(c.path)
	if err != nil {
		return err
	}
	defer f.Close()
	return walkReader(f, fn)
}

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
