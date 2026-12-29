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
	appDirName     = "dotd"
	configFileName = "dotd.yaml"
	optionsKey     = ".dotd"
)

type Rule struct {
	Extension   string
	NamePattern string
	Target      string
}

type Rules []Rule

type ParsedConfig struct {
	Folders              Rules
	DuplicateNames       Rules
	DefaultDuplicateName string
}

func (c ParsedConfig) DuplicateNameFor(fileName string) string {
	if template, ok := c.DuplicateNames.TargetFor(fileName); ok {
		return template
	}
	if c.DefaultDuplicateName != "" {
		return c.DefaultDuplicateName
	}
	return builtinDuplicateName
}

func (c ParsedConfig) TargetsOfOriginal(duplicate string) []string {
	templates := []string{c.DuplicateNameFor("")}
	for _, rule := range c.DuplicateNames {
		templates = append(templates, rule.Target)
	}
	var targets []string
	for _, template := range templates {
		original, ok := originalName(template, duplicate)
		if !ok || c.DuplicateNameFor(original) != template {
			continue
		}
		if target, ok := c.Folders.TargetFor(original); ok {
			targets = append(targets, target)
		}
	}
	return targets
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

# Options for dotd itself, not a folder.
.dotd:
  # New name for a file when its name is already taken. Placeholders: {name},
  # {n} (a counter), {date} and {ext}. Other types can have their own, e.g.
  #   .pdf: "{name}_{n}{ext}"
  #   .jpg .png: "{name}-{date}-{n}{ext}"
  #   "*invoice*": "{name}-copy{n}{ext}"
  duplicate_name:
    default: "{name} ({n}){ext}"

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
	startsOutside := strings.HasPrefix(name, "~") || filepath.IsAbs(name)
	switch {
	case !isTopLevel && startsOutside:
		return "", fmt.Errorf("%q must not be inside another folder, move it to the top level (for a real folder with that name, write \"./%s\")", name, name)
	case !isTopLevel:
		return filepath.Join(parent, name), nil
	case name == "~" || strings.HasPrefix(name, "~/"):
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("finding home directory: %w", err)
		}
		return filepath.Join(home, name[1:]), nil
	case strings.HasPrefix(name, "~"):
		return "", fmt.Errorf("%q is not supported, only ~/ for your own home folder (for a real folder with that name, write \"./%s\")", name, name)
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

func parseConfig(data []byte, root string) (ParsedConfig, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		if isUnquotedPatternError(err) {
			return ParsedConfig{}, fmt.Errorf("%w (patterns starting with * need quotes, like \"*invoice*\")", err)
		}
		return ParsedConfig{}, err
	}
	if len(doc.Content) == 0 || isNull(doc.Content[0]) {
		return ParsedConfig{}, nil
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return ParsedConfig{}, fmt.Errorf("line %d: expected `folder: extensions`", top.Line)
	}
	p := configParser{root: filepath.Clean(root)}
	if err := p.addFolder(top, ""); err != nil {
		return ParsedConfig{}, err
	}
	return p.parsed, nil
}

func isUnquotedPatternError(err error) bool {
	return strings.Contains(err.Error(), "anchor") || strings.Contains(err.Error(), "alphabetic or numeric")
}

type configParser struct {
	root   string
	parsed ParsedConfig
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func (p *configParser) addFolder(folder *yaml.Node, parent string) error {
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

		isTopLevel := parent == ""
		if isTopLevel && key.Value == optionsKey {
			if err := p.addOptions(val); err != nil {
				return err
			}
			continue
		}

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

func (p *configParser) addMatchers(val *yaml.Node, loc string) error {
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
			err = p.parsed.Folders.addExtensions(item.Value, loc)
		} else if item == val && strings.ContainsFunc(item.Value, isSeparator) {
			err = fmt.Errorf("write name patterns as a list, like [%q]", item.Value)
		} else {
			err = p.parsed.Folders.addPattern(item.Value, loc)
		}
		if err != nil {
			return fmt.Errorf("line %d: %w", item.Line, err)
		}
	}
	return nil
}

func (p *configParser) addOptions(options *yaml.Node) error {
	if isNull(options) {
		return nil
	}
	if options.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: %s holds dotd's options, use ./%s for a folder", options.Line, optionsKey, optionsKey)
	}
	seen := make(map[string]bool)
	for i := 0; i < len(options.Content); i += 2 {
		key, val := options.Content[i], options.Content[i+1]
		if seen[key.Value] {
			return fmt.Errorf("line %d: duplicate key %q", key.Line, key.Value)
		}
		seen[key.Value] = true
		if key.Value != "duplicate_name" {
			return fmt.Errorf("line %d: unknown option %q", key.Line, key.Value)
		}
		if err := p.addDuplicateNames(val); err != nil {
			return err
		}
	}
	return nil
}

func (p *configParser) addDuplicateNames(templates *yaml.Node) error {
	if isNull(templates) {
		return nil
	}
	if templates.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected `default: template` or `.ext: template`", templates.Line)
	}
	for i := 0; i < len(templates.Content); i += 2 {
		key, val := templates.Content[i], templates.Content[i+1]
		if key.Kind != yaml.ScalarNode || val.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: expected `type: template`", key.Line)
		}
		err := validateDuplicateName(val.Value)
		if err == nil {
			err = p.addDuplicateName(key.Value, val.Value)
		}
		if err != nil {
			return fmt.Errorf("line %d: %w", key.Line, err)
		}
	}
	return nil
}

func (p *configParser) addDuplicateName(fileType, template string) error {
	if fileType == "default" {
		if p.parsed.DefaultDuplicateName != "" {
			return errors.New("default is set twice")
		}
		p.parsed.DefaultDuplicateName = template
		return nil
	}

	var added Rules
	var err error
	if isPattern(fileType) {
		err = added.addPattern(fileType, template)
	} else {
		err = added.addExtensions(fileType, template)
	}
	if err != nil {
		return err
	}
	if len(added) == 0 {
		return errors.New("missing file type")
	}
	for _, rule := range added {
		if p.parsed.DuplicateNames.hasMatcherOf(rule) {
			return fmt.Errorf("%s is set twice", rule.Extension+rule.NamePattern)
		}
		p.parsed.DuplicateNames = append(p.parsed.DuplicateNames, rule)
	}
	return nil
}

func (r Rules) hasMatcherOf(other Rule) bool {
	return slices.ContainsFunc(r, func(rule Rule) bool {
		return rule.Extension == other.Extension && rule.NamePattern == other.NamePattern
	})
}

func isPattern(s string) bool {
	return strings.ContainsAny(s, "*?")
}

func isSeparator(c rune) bool {
	return c == ',' || unicode.IsSpace(c)
}

func (r *Rules) addPattern(pattern, target string) error {
	pattern = strings.ToLower(pattern)
	if _, err := path.Match(pattern, ""); err != nil {
		return fmt.Errorf("invalid name pattern %q", pattern)
	}
	*r = append(*r, Rule{NamePattern: pattern, Target: target})
	return nil
}

func (r *Rules) addExtensions(list, target string) error {
	for _, item := range strings.FieldsFunc(list, isSeparator) {
		ext := normalizeExt(item)
		if ext == "" {
			continue
		}
		if strings.ContainsAny(ext, "{}") {
			return fmt.Errorf("%q is not an extension, name templates go under %s: duplicate_name:", item, optionsKey)
		}
		if ext != filepath.Ext(ext) {
			return fmt.Errorf("%q is not a single extension, use a name pattern like \"*%s\"", item, ext)
		}
		*r = append(*r, Rule{Extension: ext, Target: target})
	}
	return nil
}

func (r Rules) TargetFor(fileName string) (string, bool) {
	fileName = strings.ToLower(fileName)
	for _, rule := range r {
		if rule.matchesName(fileName) {
			return rule.Target, true
		}
	}
	ext := filepath.Ext(fileName)
	for _, rule := range r {
		if rule.Extension != "" && rule.Extension == ext {
			return rule.Target, true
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
		if !slices.Contains(dests, rule.Target) {
			dests = append(dests, rule.Target)
		}
	}
	return dests
}

func (c *Config) Load(root string) (ParsedConfig, error) {
	data, err := os.ReadFile(c.path)
	if err != nil {
		return ParsedConfig{}, err
	}
	parsed, err := parseConfig(data, root)
	if err != nil {
		return ParsedConfig{}, fmt.Errorf("%s: %w", c.path, err)
	}
	return parsed, nil
}

func (c *Config) loadLogged(root string) (ParsedConfig, error) {
	parsed, err := c.Load(root)
	if err != nil && !c.broken {
		log.Printf("config error: %v (no files will be moved until it is fixed)", err)
	} else if err == nil && c.broken {
		log.Printf("config %s: fixed", c.path)
	}
	c.broken = err != nil
	return parsed, err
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
