package src

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultEntries(t *testing.T) {
	entries := defaultEntries()
	if len(entries) == 0 {
		t.Fatal("defaultEntries() returned empty slice")
	}

	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.Extension == "" || e.Location == "" {
			t.Errorf("empty field in DefaultEntries: %+v", e)
		}
		if seen[e.Extension] {
			t.Errorf("duplicate extension %q in DefaultEntries", e.Extension)
		}
		seen[e.Extension] = true
	}
}

func TestLocationForLazy(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "dotd.conf")

	content := `# comment line

docs/pdf: .PDF
images/png: png
../outside: .bad
/abs: .abs
`
	if err := os.WriteFile(confPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := NewConfigForPath(confPath)

	cases := []struct {
		ext  string
		want string
		ok   bool
	}{
		{".pdf", "docs/pdf", true},
		{".PDF", "docs/pdf", true},
		{"pdf", "docs/pdf", true},
		{".png", "images/png", true},
		{".bad", "", false},
		{".abs", "", false},
		{".unknown", "", false},
		{"", "", false},
	}

	for _, tc := range cases {
		got, ok := cfg.LocationFor(tc.ext)
		if ok != tc.ok || got != tc.want {
			t.Errorf("LocationFor(%q) = (%q, %v), want (%q, %v)", tc.ext, got, ok, tc.want, tc.ok)
		}
	}

	// Verify live reload: appending a new rule is picked up immediately.
	if err := os.WriteFile(confPath, []byte(content+"audio/mp3: .mp3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := cfg.LocationFor(".mp3"); !ok || got != "audio/mp3" {
		t.Errorf("after live edit: LocationFor(.mp3) = (%q, %v), want (audio/mp3, true)", got, ok)
	}
}

func TestInitConfigCreatesDefault(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	cfg, err := InitConfig()
	if err != nil {
		t.Fatalf("InitConfig() error: %v", err)
	}

	confFile := filepath.Join(tmpHome, ".config", "dotd", "dotd.conf")
	if _, err := os.Stat(confFile); err != nil {
		t.Fatalf("expected %s to be created: %v", confFile, err)
	}

	if got, ok := cfg.LocationFor(".pdf"); !ok || got != "docs/pdf" {
		t.Errorf("LocationFor(.pdf) = (%q, %v), want (docs/pdf, true)", got, ok)
	}
}

func TestDestinations(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dotd.conf")
	content := "# comment\ndocs/pdf: .pdf .PDFX\nbad line\nimages/png: .png\n../out: .bad\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got := NewConfigForPath(p).Destinations()
	want := []string{"docs/pdf", "images/png"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Destinations() = %v, want %v", got, want)
	}
	if d := NewConfigForPath(filepath.Join(t.TempDir(), "missing")).Destinations(); len(d) != 0 {
		t.Errorf("missing file: got %v, want none", d)
	}
}

func writeConf(t *testing.T, content string) *Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dotd.conf")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewConfigForPath(p)
}

func TestNestedConfig(t *testing.T) {
	cfg := writeConf(t, `# top comment
docs:
  pdf: .pdf          # inline comment
  word: .DOC docx, [odt]

images:
  jpg: .jpg .jpeg
work/invoices: .inv
a:
  b:
    c:
      deep: .deep
`)
	cases := map[string]string{
		".pdf": "docs/pdf", ".doc": "docs/word", ".docx": "docs/word", ".odt": "docs/word",
		".jpeg": "images/jpg", ".inv": "work/invoices", ".deep": "a/b/c/deep",
	}
	for ext, want := range cases {
		if got, ok := cfg.LocationFor(ext); !ok || got != want {
			t.Errorf("LocationFor(%q) = (%q, %v), want %q", ext, got, ok, want)
		}
	}
	if _, ok := cfg.LocationFor(".comment"); ok {
		t.Error("inline comment text must not become an extension")
	}
}

func TestNestedConfigInvalidAndMixed(t *testing.T) {
	cfg := writeConf(t, `bad:
  ..:
    x: .escaped
  ok: .fine
/abs:
  y: .absolute
leaf: .leaf
  child: .orphan
	tabbed: .tabbed
first:
  two: .first
`)
	for ext, want := range map[string]string{".fine": "bad/ok", ".leaf": "leaf", ".first": "first/two"} {
		if got, ok := cfg.LocationFor(ext); !ok || got != want {
			t.Errorf("LocationFor(%q) = (%q, %v), want %q", ext, got, ok, want)
		}
	}
	for _, ext := range []string{".escaped", ".absolute", ".orphan", ".tabbed"} {
		if got, ok := cfg.LocationFor(ext); ok {
			t.Errorf("LocationFor(%q) = %q, want no rule", ext, got)
		}
	}
}

func TestDefaultEntriesBackCompat(t *testing.T) {
	got := map[string]string{}
	for _, e := range defaultEntries() {
		got[e.Extension] = e.Location
	}
	for ext, want := range map[string]string{
		".pdf": "docs/pdf", ".png": "images/png", ".jpg": "images/jpg", ".txt": "docs/text",
		".md": "docs/markdown", ".xlsx": "docs/excel", ".pptx": "docs/presentations",
		".html": "web/html", ".css": "web/css", ".js": "web/javascript",
		".ipynb": "code/python", ".zip": "archives/zip", ".tar": "archives/tar",
		".docx": "docs/word", ".mkv": "video/mkv", ".deb": "installers/linux",
	} {
		if got[ext] != want {
			t.Errorf("default %s = %q, want %q", ext, got[ext], want)
		}
	}
}

func TestDestinationsNested(t *testing.T) {
	cfg := writeConf(t, "a:\n  b: .x .y\n  c: .z\n")
	got := cfg.Destinations()
	if len(got) != 2 || got[0] != "a/b" || got[1] != "a/c" {
		t.Errorf("Destinations() = %v, want [a/b a/c]", got)
	}
}

func TestConfigErrorLoggedOncePerState(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	p := filepath.Join(t.TempDir(), "dotd.conf")
	cfg := NewConfigForPath(p)
	for i := 0; i < 3; i++ {
		cfg.LocationFor(".pdf") // file is missing
	}
	if n := strings.Count(buf.String(), "no files will be moved"); n != 1 {
		t.Fatalf("broken config logged %d times, want 1:\n%s", n, buf.String())
	}

	if err := os.WriteFile(p, []byte("docs: .pdf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.LocationFor(".pdf")
	cfg.LocationFor(".pdf")
	if n := strings.Count(buf.String(), "readable again"); n != 1 {
		t.Fatalf("recovery logged %d times, want 1:\n%s", n, buf.String())
	}
}

func TestLegacyFormatIsIgnored(t *testing.T) {
	cfg := writeConf(t, ".pdf = docs/pdf\n")
	if got, ok := cfg.LocationFor(".pdf"); ok {
		t.Errorf("legacy line produced a rule: %q", got)
	}
}
