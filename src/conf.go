package src

import (
	"bufio"
	"errors"
	"fmt"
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

// DefaultEntries returns the built-in extension-to-folder rules.
func DefaultEntries() []FileConfig {
	return []FileConfig{
		{Extension: ".pdf", Location: "docs/pdf"},
		{Extension: ".png", Location: "images/png"},
		{Extension: ".jpg", Location: "images/jpg"},
		{Extension: ".txt", Location: "docs/text"},
		{Extension: ".md", Location: "docs/markdown"},
		{Extension: ".xlsx", Location: "docs/excel"},
		{Extension: ".pptx", Location: "docs/presentations"},
		{Extension: ".html", Location: "web/html"},
		{Extension: ".css", Location: "web/css"},
		{Extension: ".js", Location: "web/javascript"},
		{Extension: ".ipynb", Location: "code/python"},
		{Extension: ".zip", Location: "archives/zip"},
		{Extension: ".tar", Location: "archives/tar"},
	}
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

// writeDefaultConfig writes the built-in rules to path in "ext = location" format.
func writeDefaultConfig(path string) error {
	var b strings.Builder
	b.WriteString("# dotd configuration: <extension> = <destination_folder>\n")
	for _, f := range DefaultEntries() {
		fmt.Fprintf(&b, "%s = %s\n", f.Extension, f.Location)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}

// parseLine parses a single non-empty, non-comment config line ("ext = location").
func parseLine(line string) (string, string, error) {
	extRaw, locRaw, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", fmt.Errorf("expected 'extension = location', got %q", line)
	}

	ext := strings.ToLower(strings.TrimSpace(extRaw))
	if ext == "" || ext == "." {
		return "", "", errors.New("empty extension")
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}

	loc := filepath.Clean(strings.TrimSpace(locRaw))
	if loc == "." || filepath.IsAbs(loc) || loc == ".." ||
		strings.HasPrefix(loc, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("extension %q: invalid location %q (must be a relative path inside the root)", ext, locRaw)
	}
	return ext, loc, nil
}

// LocationFor lazily searches dotd.conf on disk for the destination folder
// matching ext, avoiding holding the full rule set in memory.
func (c *Config) LocationFor(ext string) (string, bool) {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || ext == "." {
		return "", false
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}

	f, err := os.Open(c.path)
	if err != nil {
		return "", false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ruleExt, loc, err := parseLine(line)
		if err != nil {
			continue
		}
		if ruleExt == ext {
			return loc, true
		}
	}
	return "", false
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
