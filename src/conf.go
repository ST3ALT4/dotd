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
	"unicode"

	"go.yaml.in/yaml/v3"
)

const (
	appDirName        = "dotd"
	configFileName    = "dotd.yaml"
	oldConfigFileName = "dotd.conf"
)

type Rule struct {
	Extension string
	Location  string
}

type Rules []Rule

type Config struct {
	path   string
	broken bool
}

func NewConfigForPath(path string) *Config {
	return &Config{path: path}
}

const defaultConf = `# dotd configuration.
#
# This is a YAML file. Keys are nested folders, and the innermost key lists the
# extensions that go there, e.g. .jpg files go to images/jpg. Both list styles
# work:
#   word: .doc .docx
#   word: [.doc, .docx]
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

func parseRules(data []byte) (Rules, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || isNull(doc.Content[0]) {
		return nil, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: expected `folder: extensions`", root.Line)
	}
	var rules Rules
	if err := rules.addFolder(root, ""); err != nil {
		return nil, err
	}
	return rules, nil
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func (r *Rules) addFolder(folder *yaml.Node, parent string) error {
	seen := make(map[string]bool)
	for i := 0; i < len(folder.Content); i += 2 {
		key, val := folder.Content[i], folder.Content[i+1]
		if key.Kind != yaml.ScalarNode || strings.TrimSpace(key.Value) == "" {
			return fmt.Errorf("line %d: folder name must be plain text", key.Line)
		}
		if seen[key.Value] {
			return fmt.Errorf("line %d: duplicate key %q", key.Line, key.Value)
		}
		seen[key.Value] = true

		loc, err := validateLocation(filepath.Join(parent, key.Value))
		if err != nil {
			return fmt.Errorf("line %d: %w", key.Line, err)
		}
		if val.Kind == yaml.MappingNode {
			err = r.addFolder(val, loc)
		} else {
			err = r.addExtensions(val, loc)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *Rules) addExtensions(val *yaml.Node, loc string) error {
	items := []*yaml.Node{val}
	if val.Kind == yaml.SequenceNode {
		items = val.Content
	}
	for _, item := range items {
		if item.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: %s: expected extensions", item.Line, loc)
		}
		if isNull(item) {
			continue
		}
		for _, e := range strings.FieldsFunc(item.Value, isSeparator) {
			if ext := normalizeExt(e); ext != "" {
				*r = append(*r, Rule{Extension: ext, Location: loc})
			}
		}
	}
	return nil
}

func isSeparator(c rune) bool {
	return c == ',' || unicode.IsSpace(c)
}

func (r Rules) LocationFor(ext string) (string, bool) {
	ext = normalizeExt(ext)
	for _, rule := range r {
		if rule.Extension == ext {
			return rule.Location, true
		}
	}
	return "", false
}

func (r Rules) Destinations() []string {
	var dests []string
	for _, rule := range r {
		if !slices.Contains(dests, rule.Location) {
			dests = append(dests, rule.Location)
		}
	}
	return dests
}

func (c *Config) Load() (Rules, error) {
	data, err := os.ReadFile(c.path)
	if err != nil {
		return nil, err
	}
	rules, err := parseRules(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.path, err)
	}
	return rules, nil
}

func (c *Config) loadLogged() (Rules, error) {
	rules, err := c.Load()
	if err != nil && !c.broken {
		log.Printf("config error: %v (no files will be moved until it is fixed)", err)
	} else if err == nil && c.broken {
		log.Printf("config %s: fixed", c.path)
	}
	c.broken = err != nil
	return rules, err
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
	if old := filepath.Join(dir, oldConfigFileName); fileExists(old) {
		log.Printf("%s is no longer read, using default rules; to keep your rules run: mv %s %s", old, old, file)
	}
	return &Config{path: file}, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
