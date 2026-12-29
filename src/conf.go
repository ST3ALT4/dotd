package src

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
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
	Extension   string
	NamePattern string
	Location    string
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
#
# Files can also be matched by name, using * and ? as wildcards. Folders that
# start with ~/ or / are outside Downloads:
#   ~/Documents/invoices: ["*invoice*.pdf", "*receipt*"]
#   ~/Pictures/screenshots: ["Screenshot*"]
#
# Name patterns win over extensions. Otherwise the first matching rule wins.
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

func resolveFolder(name, parent, root string) (string, error) {
	if slices.Contains(strings.Split(name, "/"), "..") {
		return "", fmt.Errorf("invalid folder %q: `..` is not allowed", name)
	}
	isTopLevel := parent == ""
	switch {
	case !isTopLevel:
		return filepath.Join(parent, name), nil
	case name == "~" || strings.HasPrefix(name, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("finding home directory: %w", err)
		}
		return filepath.Join(home, name[1:]), nil
	case filepath.IsAbs(name):
		return filepath.Clean(name), nil
	default:
		return filepath.Join(root, name), nil
	}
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

func parseRules(data []byte, root string) (Rules, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		if isUnquotedPatternError(err) {
			return nil, fmt.Errorf("%w (patterns starting with * need quotes, like \"*invoice*\")", err)
		}
		return nil, err
	}
	if len(doc.Content) == 0 || isNull(doc.Content[0]) {
		return nil, nil
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: expected `folder: extensions`", top.Line)
	}
	p := ruleParser{root: filepath.Clean(root)}
	if err := p.addFolder(top, ""); err != nil {
		return nil, err
	}
	return p.rules, nil
}

func isUnquotedPatternError(err error) bool {
	return strings.Contains(err.Error(), "anchor") || strings.Contains(err.Error(), "alphabetic or numeric")
}

type ruleParser struct {
	root  string
	rules Rules
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func (p *ruleParser) addFolder(folder *yaml.Node, parent string) error {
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

		loc, err := resolveFolder(strings.TrimSpace(key.Value), parent, p.root)
		if err != nil {
			return fmt.Errorf("line %d: %w", key.Line, err)
		}
		if val.Kind == yaml.MappingNode {
			err = p.addFolder(val, loc)
		} else {
			err = p.addMatchers(val, loc)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *ruleParser) addMatchers(val *yaml.Node, loc string) error {
	items := []*yaml.Node{val}
	if val.Kind == yaml.SequenceNode {
		items = val.Content
	}
	for _, item := range items {
		if item.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: expected extensions or name patterns", item.Line)
		}
		if isNull(item) {
			continue
		}
		if loc == p.root {
			return fmt.Errorf("line %d: %s is the folder being sorted, choose another one", item.Line, loc)
		}
		var err error
		if !isPattern(item.Value) {
			err = p.addExtensions(item.Value, loc)
		} else if item == val && strings.ContainsFunc(item.Value, isSeparator) {
			err = fmt.Errorf("write name patterns as a list, like [%q]", item.Value)
		} else {
			err = p.addPattern(item.Value, loc)
		}
		if err != nil {
			return fmt.Errorf("line %d: %w", item.Line, err)
		}
	}
	return nil
}

func isPattern(s string) bool {
	return strings.ContainsAny(s, "*?")
}

func isSeparator(c rune) bool {
	return c == ',' || unicode.IsSpace(c)
}

func (p *ruleParser) addPattern(pattern, loc string) error {
	pattern = strings.ToLower(pattern)
	if _, err := path.Match(pattern, ""); err != nil {
		return fmt.Errorf("invalid name pattern %q", pattern)
	}
	p.rules = append(p.rules, Rule{NamePattern: pattern, Location: loc})
	return nil
}

func (p *ruleParser) addExtensions(list, loc string) error {
	for _, item := range strings.FieldsFunc(list, isSeparator) {
		ext := normalizeExt(item)
		if ext == "" {
			continue
		}
		if ext != filepath.Ext(ext) {
			return fmt.Errorf("%q is not a single extension, use a name pattern like \"*%s\"", item, ext)
		}
		p.rules = append(p.rules, Rule{Extension: ext, Location: loc})
	}
	return nil
}

func (r Rules) LocationFor(fileName string) (string, bool) {
	fileName = strings.ToLower(fileName)
	for _, rule := range r {
		if rule.matchesName(fileName) {
			return rule.Location, true
		}
	}
	ext := filepath.Ext(fileName)
	for _, rule := range r {
		if rule.Extension != "" && rule.Extension == ext {
			return rule.Location, true
		}
	}
	return "", false
}

func (r Rule) matchesName(lowerName string) bool {
	if r.NamePattern == "" {
		return false
	}
	matched, _ := path.Match(r.NamePattern, lowerName)
	return matched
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

func (c *Config) Load(root string) (Rules, error) {
	data, err := os.ReadFile(c.path)
	if err != nil {
		return nil, err
	}
	rules, err := parseRules(data, root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.path, err)
	}
	return rules, nil
}

func (c *Config) loadLogged(root string) (Rules, error) {
	rules, err := c.Load(root)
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
