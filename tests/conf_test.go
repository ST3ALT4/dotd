package tests

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ST3ALT4/dotd/src"
)

func TestDefaultEntries(t *testing.T) {
	entries := src.DefaultEntries()
	if len(entries) == 0 {
		t.Fatal("DefaultEntries() returned empty slice")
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

.PDF = docs/pdf
png = images/png
.bad = ../outside
.abs = /etc/passwd
`
	if err := os.WriteFile(confPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := src.NewConfigForPath(confPath)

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
	if err := os.WriteFile(confPath, []byte(content+".mp3 = audio/mp3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok := cfg.LocationFor(".mp3"); !ok || got != "audio/mp3" {
		t.Errorf("after live edit: LocationFor(.mp3) = (%q, %v), want (audio/mp3, true)", got, ok)
	}
}

func TestInitConfigCreatesDefault(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	cfg, err := src.InitConfig()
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
	content := "# comment\n.pdf = docs/pdf\n.PDFX = docs/pdf\nbad line\n.png = images/png\n.bad = ../out\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got := src.NewConfigForPath(p).Destinations()
	want := []string{"docs/pdf", "images/png"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Destinations() = %v, want %v", got, want)
	}
	if d := src.NewConfigForPath(filepath.Join(t.TempDir(), "missing")).Destinations(); len(d) != 0 {
		t.Errorf("missing file: got %v, want none", d)
	}
}

func writeConf(t *testing.T, content string) *src.Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dotd.conf")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return src.NewConfigForPath(p)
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
	cfg := writeConf(t, `.legacy = old/place
bad:
  ..:
    x: .escaped
  ok: .fine
/abs:
  y: .absolute
leaf: .leaf
  child: .orphan
	tabbed: .tabbed
.first = one
first:
  two: .first
`)
	for ext, want := range map[string]string{".legacy": "old/place", ".fine": "bad/ok", ".leaf": "leaf", ".first": "one"} {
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
	for _, e := range src.DefaultEntries() {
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
	cfg := writeConf(t, "a:\n  b: .x .y\n  c: .z\n.q = a/b\n")
	got := cfg.Destinations()
	if len(got) != 2 || got[0] != "a/b" || got[1] != "a/c" {
		t.Errorf("Destinations() = %v, want [a/b a/c]", got)
	}
}
