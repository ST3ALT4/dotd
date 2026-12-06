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
