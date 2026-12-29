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

func mustParse(t *testing.T, content string) ParsedConfig {
	t.Helper()
	parsed, err := parseConfig([]byte(content), testRoot)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	return parsed
}

func mustParseFolders(t *testing.T, content string) Rules {
	t.Helper()
	return mustParse(t, content).Folders
}

func checkLocations(t *testing.T, rules Rules, want map[string]string) {
	t.Helper()
	for name, loc := range want {
		if !filepath.IsAbs(loc) {
			loc = filepath.Join(testRoot, loc)
		}
		if got, ok := rules.TargetFor(name); !ok || got != loc {
			t.Errorf("TargetFor(%q) = (%q, %v), want %q", name, got, ok, loc)
		}
	}
}

func TestDefaultConf(t *testing.T) {
	rules := mustParseFolders(t, defaultConf)
	seen := make(map[string]bool)
	for _, r := range rules {
		if !isWithin(r.Target, testRoot) {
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
	rules := mustParseFolders(t, "docs/pdf: .PDF\nimages/png: png\n")
	checkLocations(t, rules, map[string]string{
		"x.pdf": "docs/pdf", ".PDF": "docs/pdf", "a.b.PDF": "docs/pdf", ".png": "images/png",
	})
	for _, ext := range []string{".unknown", "", "pdf"} {
		if got, ok := rules.TargetFor(ext); ok {
			t.Errorf("TargetFor(%q) = %q, want no rule", ext, got)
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
			want := Rules{{Extension: ".doc", Target: testRoot + "/w"}, {Extension: ".docx", Target: testRoot + "/w"}}
			if got := mustParseFolders(t, content); !slices.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}

func TestNumericExtensionsStayText(t *testing.T) {
	checkLocations(t, mustParseFolders(t, "parts: [001, .5]\n"), map[string]string{".001": "parts", ".5": "parts"})
}

func TestNestedFoldersAndFirstMatchWins(t *testing.T) {
	rules := mustParseFolders(t, `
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
	rules := mustParseFolders(t, `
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
	rules := mustParseFolders(t, `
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
		if rules := mustParseFolders(t, content); len(rules) != 0 {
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
		"nested home":       {"docs:\n  ~/Documents: .y\n", "line 2: \"~/Documents\" must not be inside another folder"},
		"nested absolute":   {"docs:\n  /mnt/usb: .y\n", "line 2: \"/mnt/usb\" must not be inside another folder"},
		"other user's home": {"~bob/x: .y\n", "line 1: \"~bob/x\" is not supported"},
		"unquoted pattern":  {"a: [*invoice*]\n", "need quotes"},
		"unquoted simple":   {"a: *invoice\n", "need quotes"},
		"unquoted ext":      {"a: [*.pdf]\n", "need quotes"},
		"pattern string":    {"a: My Report*\n", "line 1: write name patterns as a list"},
		"bad pattern":       {"a: ['x*[']\n", "line 1: invalid name pattern"},
		"bad pattern start": {"a: ['[x*']\n", "line 1: invalid name pattern"},
		"bad pattern later": {"a: ['*a*b*[c']\n", "line 1: invalid name pattern"},
		"options as folder": {".dotd: .x\n", "line 1: .dotd holds dotd's options, use ./.dotd"},
		"unknown option":    {".dotd:\n  dup: x\n", `line 2: unknown option "dup"`},
		"options key typo":  {".dotdd:\n  duplicate_name:\n    .pdf: '{name}_{n}{ext}'\n", "line 3: "},
		"not per type":      {".dotd:\n  duplicate_name: '{name}{n}{ext}'\n", "line 2: expected"},
		"no counter":        {".dotd: {duplicate_name: {.a: '{name}{ext}'}}\n", "needs {n}"},
		"no extension":      {".dotd: {duplicate_name: {.a: '{name}{n}'}}\n", "must end with {ext}"},
		"placeholder typo":  {".dotd: {duplicate_name: {.a: '{nam}{n}{ext}'}}\n", "unknown placeholder {nam}"},
		"open brace":        {".dotd: {duplicate_name: {.a: '{name{n}{ext}'}}\n", "unmatched brace"},
		"slash in template": {".dotd: {duplicate_name: {.a: 'x/{n}{ext}'}}\n", "without /"},
		"type set twice":    {".dotd:\n  duplicate_name:\n    .a .b: '{n}{ext}'\n    .B: '{n}{ext}'\n", "line 4: .b is set twice"},
		"default twice":     {".dotd:\n  duplicate_name:\n    default: '{n}{ext}'\n    default: '{n}{ext}'\n", "line 4: default is set twice"},
		"double extension":  {"a: .tar.gz\n", `use a name pattern like "*.tar.gz"`},
		"empty name":        {"'': .y\n", "line 1: folder name"},
		"map inside list":   {"a:\n  - b: .x\n", "line 2: expected extensions"},
		"children of rules": {"a: .x\n  b: .y\n", "line "},
		"cyclic alias":      {"a: &x\n  b: *x\n", "line 2"},
	} {
		t.Run(name, func(t *testing.T) {
			rules, err := parseConfig([]byte(tc.content), testRoot)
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
	if !exists(filepath.Join(home, ".config", "dotd", "dotd.yaml")) {
		t.Fatal("dotd.yaml was not created")
	}
	rules, err := cfg.Load(testRoot)
	if err != nil {
		t.Fatal(err)
	}
	checkLocations(t, rules.Folders, map[string]string{".pdf": "docs/pdf"})
	if buf.Len() != 0 {
		t.Errorf("unexpected log output: %s", buf.String())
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

func TestDuplicateNameFor(t *testing.T) {
	parsed := mustParse(t, `
.dotd:
  duplicate_name:
    default: "{name}+{n}{ext}"
    .jpg PNG: "{name}-{date}-{n}{ext}"
    .pdf: "{name}_{n}{ext}"
    "*invoice*": "{name}-copy{n}{ext}"
./.dotd: .x
docs: {.dotd: .y}
`)
	for name, want := range map[string]string{
		"a.txt": "{name}+{n}{ext}", "a.JPG": "{name}-{date}-{n}{ext}", "a.png": "{name}-{date}-{n}{ext}",
		"a.pdf": "{name}_{n}{ext}", "My Invoice.pdf": "{name}-copy{n}{ext}",
	} {
		if got := parsed.DuplicateNameFor(name); got != want {
			t.Errorf("DuplicateNameFor(%q) = %q, want %q", name, got, want)
		}
	}
	checkLocations(t, parsed.Folders, map[string]string{".x": ".dotd", ".y": "docs/.dotd"})
}

func TestDuplicateNameDefaultsWithoutOptions(t *testing.T) {
	for _, content := range []string{"a: .x\n", ".dotd:\na: .x\n", ".dotd: {duplicate_name: }\n", defaultConf} {
		if got := mustParse(t, content).DuplicateNameFor("a.x"); got != builtinDuplicateName {
			t.Errorf("got %q, want %q", got, builtinDuplicateName)
		}
	}
}

func TestTildeFolderCanBeEscaped(t *testing.T) {
	rules := mustParseFolders(t, "./~old: .x\ndocs: {./~old: .y}\n")
	checkLocations(t, rules, map[string]string{".x": "~old", ".y": "docs/~old"})
}
