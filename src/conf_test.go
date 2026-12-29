package src

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testRoot = "/home/me/Downloads"

func mustParse(t *testing.T, content string) Rules {
	t.Helper()
	rules, err := parseRules([]byte(content), testRoot)
	if err != nil {
		t.Fatalf("parseRules: %v", err)
	}
	return rules
}

func checkLocations(t *testing.T, rules Rules, want map[string]string) {
	t.Helper()
	for name, loc := range want {
		if !filepath.IsAbs(loc) {
			loc = filepath.Join(testRoot, loc)
		}
		if got, ok := rules.LocationFor(name); !ok || got != loc {
			t.Errorf("LocationFor(%q) = (%q, %v), want %q", name, got, ok, loc)
		}
	}
}

func TestDefaultConf(t *testing.T) {
	rules := mustParse(t, defaultConf)
	seen := make(map[string]bool)
	for _, r := range rules {
		if !isWithin(r.Location, testRoot) {
			t.Errorf("default rule %v leaves the Downloads folder", r)
		}
		if seen[r.Extension] {
			t.Errorf("duplicate extension %q in the default config", r.Extension)
		}
		seen[r.Extension] = true
	}
	checkLocations(t, rules, map[string]string{
		".pdf": "docs/pdf", ".png": "images/png", ".jpg": "images/jpg", ".txt": "docs/text",
		".md": "docs/markdown", ".xlsx": "docs/excel", ".pptx": "docs/presentations",
		".html": "web/html", ".css": "web/css", ".js": "web/javascript",
		".ipynb": "code/python", ".zip": "archives/zip", ".tar": "archives/tar", ".7z": "archives/7z",
		".docx": "docs/word", ".mkv": "video/mkv", ".deb": "installers/linux",
	})
}

func TestLocationForNormalizesExtension(t *testing.T) {
	rules := mustParse(t, "docs/pdf: .PDF\nimages/png: png\n")
	checkLocations(t, rules, map[string]string{
		"x.pdf": "docs/pdf", ".PDF": "docs/pdf", "a.b.PDF": "docs/pdf", ".png": "images/png",
	})
	for _, ext := range []string{".unknown", "", "pdf"} {
		if got, ok := rules.LocationFor(ext); ok {
			t.Errorf("LocationFor(%q) = %q, want no rule", ext, got)
		}
	}
}

func TestExtensionListStyles(t *testing.T) {
	for name, content := range map[string]string{
		"spaces":     "w: .doc .docx  # .comment",
		"commas":     "w: .doc, .docx",
		"flow list":  "w: [.doc, docx]",
		"flow space": "w: [.doc .docx]",
		"block list": "w:\n  - .doc\n  - '.docx'",
		"quoted":     `"w": ".doc .docx"`,
	} {
		t.Run(name, func(t *testing.T) {
			want := Rules{{Extension: ".doc", Location: testRoot + "/w"}, {Extension: ".docx", Location: testRoot + "/w"}}
			if got := mustParse(t, content); !slices.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestNumericExtensionsStayText(t *testing.T) {
	checkLocations(t, mustParse(t, "parts: [001, .5]\n"), map[string]string{".001": "parts", ".5": "parts"})
}

func TestNestedFoldersAndFirstMatchWins(t *testing.T) {
	rules := mustParse(t, `
a:
  b:
    c: .deep .dup
work/invoices: .inv
work: {invoices: .dup}
empty:
`)
	checkLocations(t, rules, map[string]string{".deep": "a/b/c", ".inv": "work/invoices", ".dup": "a/b/c"})
	if got, want := rules.Destinations(), []string{testRoot + "/a/b/c", testRoot + "/work/invoices"}; !slices.Equal(got, want) {
		t.Errorf("Destinations() = %v, want %v", got, want)
	}
}

func TestNamePatterns(t *testing.T) {
	rules := mustParse(t, `
docs: .pdf
invoices: ["*Invoice*.pdf", "tax ????.pdf"]
late: ["*invoice*"]
shots: Screenshot*
`)
	checkLocations(t, rules, map[string]string{
		"plain.pdf": "docs", "ACME INVOICE 7.pdf": "invoices", "Tax 2026.pdf": "invoices",
		"tax 26.pdf": "docs", "invoice.txt": "late", "Screenshot 1.png": "shots",
	})
}

func TestFoldersOutsideDownloads(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	rules := mustParse(t, `
~/Documents:
  pdf: .pdf
/mnt/usb/movies: .mkv
~/Downloads/zips: .zip
~: .home
`)
	checkLocations(t, rules, map[string]string{
		".pdf": "/home/me/Documents/pdf", ".mkv": "/mnt/usb/movies", ".zip": "zips", ".home": "/home/me",
	})
}

func TestEmptyConfigHasNoRules(t *testing.T) {
	for _, content := range []string{"", "# only a comment\n", "---\n"} {
		if rules := mustParse(t, content); len(rules) != 0 {
			t.Errorf("%q: got %v, want no rules", content, rules)
		}
	}
}

func TestInvalidConfigReportsLine(t *testing.T) {
	for name, tc := range map[string]struct{ content, want string }{
		"syntax":            {"a: .x\nb: [.y\n", "line "},
		"tab indent":        {"a:\n\tb: .x\n", "line 2"},
		"old format":        {".pdf = docs/pdf\n", "line 1"},
		"duplicate key":     {"a: .x\na: .y\n", "line 2: duplicate"},
		"parent path":       {"a: .x\n../out: .y\n", "line 2: invalid folder"},
		"nested parent":     {"a:\n  ..: .y\n", "line 2: invalid folder"},
		"hidden parent":     {"~/a/../b: .y\n", "line 1: invalid folder"},
		"Downloads itself":  {testRoot + ": .y\n", "line 1: /home/me/Downloads is the folder being sorted"},
		"dot":               {".: .y\n", "line 1: /home/me/Downloads is the folder being sorted"},
		"unquoted pattern":  {"a: [*invoice*]\n", "need quotes"},
		"unquoted simple":   {"a: *invoice\n", "need quotes"},
		"unquoted ext":      {"a: [*.pdf]\n", "need quotes"},
		"pattern string":    {"a: My Report*\n", "line 1: write name patterns as a list"},
		"bad pattern":       {"a: ['x*[']\n", "line 1: invalid name pattern"},
		"bad pattern start": {"a: ['[x*']\n", "line 1: invalid name pattern"},
		"bad pattern later": {"a: ['*a*b*[c']\n", "line 1: invalid name pattern"},
		"double extension":  {"a: .tar.gz\n", `use a name pattern like "*.tar.gz"`},
		"empty name":        {"'': .y\n", "line 1: folder name"},
		"map inside list":   {"a:\n  - b: .x\n", "line 2: expected extensions"},
		"children of rules": {"a: .x\n  b: .y\n", "line "},
		"cyclic alias":      {"a: &x\n  b: *x\n", "line 2"},
	} {
		t.Run(name, func(t *testing.T) {
			rules, err := parseRules([]byte(tc.content), testRoot)
			if err == nil {
				t.Fatalf("got rules %v, want an error", rules)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestInitConfigCreatesDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	cfg, err := InitConfig()
	if err != nil {
		t.Fatalf("InitConfig: %v", err)
	}
	if !fileExists(filepath.Join(home, ".config", "dotd", "dotd.yaml")) {
		t.Fatal("dotd.yaml was not created")
	}
	rules, err := cfg.Load(testRoot)
	if err != nil {
		t.Fatal(err)
	}
	checkLocations(t, rules, map[string]string{".pdf": "docs/pdf"})
	if buf.Len() != 0 {
		t.Errorf("unexpected log output: %s", buf.String())
	}
}

func TestInitConfigWarnsAboutOldFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	touch(t, filepath.Join(home, ".config", "dotd", "dotd.conf"))
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	for range 2 {
		if _, err := InitConfig(); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(buf.String(), "no longer read"); n != 1 {
		t.Errorf("warned %d times, want 1:\n%s", n, buf.String())
	}
}

func TestConfigErrorLoggedOncePerState(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	p := filepath.Join(t.TempDir(), "dotd.yaml")
	cfg := NewConfigForPath(p)
	for range 3 {
		cfg.loadLogged(testRoot)
	}
	if n := strings.Count(buf.String(), "no files will be moved"); n != 1 {
		t.Fatalf("broken config logged %d times, want 1:\n%s", n, buf.String())
	}

	if err := os.WriteFile(p, []byte("docs: .pdf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.loadLogged(testRoot)
	cfg.loadLogged(testRoot)
	if n := strings.Count(buf.String(), "fixed\n"); n != 1 {
		t.Fatalf("recovery logged %d times, want 1:\n%s", n, buf.String())
	}
}
