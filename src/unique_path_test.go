package src

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUniquePath_NoCollision(t *testing.T) {
	dir := t.TempDir()
	got := uniquePath(dir, "file.txt", builtinDuplicateName)
	want := filepath.Join(dir, "file.txt")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUniquePath_SingleCollision(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "file.txt"))

	got := uniquePath(dir, "file.txt", builtinDuplicateName)
	want := filepath.Join(dir, "file (1).txt")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUniquePath_MultipleCollisions(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "file.txt"))
	touch(t, filepath.Join(dir, "file (1).txt"))
	touch(t, filepath.Join(dir, "file (2).txt"))

	got := uniquePath(dir, "file.txt", builtinDuplicateName)
	want := filepath.Join(dir, "file (3).txt")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUniquePath_PreservesExtension(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "archive.tar.gz"))

	got := uniquePath(dir, "archive.tar.gz", builtinDuplicateName)
	want := filepath.Join(dir, "archive.tar (1).gz")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUniquePath_NoExtensionFile(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "README"))

	got := uniquePath(dir, "README", builtinDuplicateName)
	want := filepath.Join(dir, "README (1)")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUniquePath_SymlinkCountsAsOccupied(t *testing.T) {
	dir := t.TempDir()

	target := filepath.Join(dir, "real.pdf")
	touch(t, target)
	link := filepath.Join(dir, "link.pdf")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	got := uniquePath(dir, "link.pdf", builtinDuplicateName)
	want := filepath.Join(dir, "link (1).pdf")
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDuplicateName(t *testing.T) {
	date := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	for template, want := range map[string]string{
		builtinDuplicateName:        "report (2).pdf",
		"{name}_{n}{ext}":           "report_2.pdf",
		"{date} {name}-{n}{ext}":    "2026-12-29 report-2.pdf",
		"{name}-{n}-{name}{n}{ext}": "report-2-report2.pdf",
	} {
		if got := duplicateName(template, "report.pdf", 2, date); got != want {
			t.Errorf("%q: got %q, want %q", template, got, want)
		}
	}
	if got := duplicateName("{name}_{n}{ext}", "{n}.pdf", 2, date); got != "{n}_2.pdf" {
		t.Errorf("placeholders in the file name were replaced: %q", got)
	}
}

func TestMove_NameTooLongForDuplicateFails(t *testing.T) {
	root := t.TempDir()
	name := strings.Repeat("a", 251) + ".pdf"
	touch(t, filepath.Join(root, name))
	touch(t, filepath.Join(root, "docs", name))
	tracker := newTestTracker(root, minimalCfg(t))
	if _, err := tracker.move(filepath.Join(root, name), filepath.Join(root, "docs"), builtinDuplicateName); err == nil {
		t.Error("expected an error")
	}
	if !exists(filepath.Join(root, name)) {
		t.Error("the original file was lost")
	}
}

func TestOriginalName(t *testing.T) {
	for _, tc := range []struct{ template, duplicate, want string }{
		{builtinDuplicateName, "scan-0001 (1).pdf", "scan-0001.pdf"},
		{builtinDuplicateName, "backup.tar (12).gz", "backup.tar.gz"},
		{builtinDuplicateName, "README (1)", "README"},
		{builtinDuplicateName, "report.pdf", ""},
		{"{name}_{n}{ext}", "a_b_2.pdf", "a_b.pdf"},
		{"{date} {name}-{n}{ext}", "2026-12-29 a-1.pdf", "a.pdf"},
		{"{name}.{n}{ext}", "a.3.pdf", "a.pdf"},
		{"{date}-{n}{ext}", "2026-12-29-1.pdf", ""},
	} {
		got, ok := originalName(tc.template, tc.duplicate)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("originalName(%q, %q) = %q, %v, want %q", tc.template, tc.duplicate, got, ok, tc.want)
		}
	}
}
