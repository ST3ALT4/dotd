package src

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func minimalCfg(t *testing.T) *Config {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dotd.yaml")
	if err := os.WriteFile(p, []byte("docs/pdf: .pdf\nimages/png: .png\n"), 0o644); err != nil {
		t.Fatalf("write minimalCfg: %v", err)
	}
	return NewConfigForPath(p)
}

func newTestTracker(root string, cfg *Config) *Tracker {
	tr := NewTracker(root, cfg)
	tr.minAge = 0
	return tr
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatalf("touch %s: %v", path, err)
	}
}

func TestDownloadsDir_ContainsDownloads(t *testing.T) {
	dir, err := DownloadsDir()
	if err != nil {
		t.Fatalf("DownloadsDir: %v", err)
	}
	if filepath.Base(dir) != "Downloads" {
		t.Errorf("got %q, want path ending in Downloads", dir)
	}
}

func waitForMtime() { time.Sleep(10 * time.Millisecond) }

func TestScan_DoesNotMoveNewFile(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "report.pdf"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()

	dest := filepath.Join(root, "docs/pdf", "report.pdf")
	if _, err := os.Stat(dest); err == nil {
		t.Error("file was moved on the first scan; expected it to stay in root")
	}
	if _, err := os.Stat(filepath.Join(root, "report.pdf")); err != nil {
		t.Error("original file should still be in root after first scan")
	}
}

func TestScan_MovesStableFileOnSecondScan(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "photo.png"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	dest := filepath.Join(root, "images/png", "photo.png")
	if _, err := os.Stat(dest); err != nil {
		t.Errorf("file not found at destination %s: %v", dest, err)
	}
	if _, err := os.Stat(filepath.Join(root, "photo.png")); err == nil {
		t.Error("original file should have been removed from root")
	}
}

func TestScan_ChangingFileIsNotMoved(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	p := filepath.Join(root, "big.pdf")
	if err := os.WriteFile(p, []byte("part1"), 0o644); err != nil {
		t.Fatal(err)
	}

	tracker := newTestTracker(root, cfg)
	tracker.Scan()

	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("part2")
	f.Close()

	tracker.Scan()

	dest := filepath.Join(root, "docs/pdf", "big.pdf")
	if _, err := os.Stat(dest); err == nil {
		t.Error("actively-written file should not have been moved")
	}
}

func TestScan_SkipsPartialExtensions(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	partials := []string{
		"download.crdownload",
		"download.part",
		"download.download",
		"download.opdownload",
		"download.partial",
		"download.tmp",
	}
	for _, name := range partials {
		touch(t, filepath.Join(root, name))
	}

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	for _, name := range partials {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("partial file %s was incorrectly removed from root", name)
		}
	}
}

func TestScan_SkipsHiddenFiles(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, ".hidden.pdf"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if _, err := os.Stat(filepath.Join(root, ".hidden.pdf")); err != nil {
		t.Error("hidden file should not be moved")
	}
}

func TestScan_SkipsUnknownExtensions(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "notes.xyz"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if _, err := os.Stat(filepath.Join(root, "notes.xyz")); err != nil {
		t.Error("file with unknown extension should not be moved")
	}
}

func TestScan_SkipsSubdirectories(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	subDir := filepath.Join(root, "subdir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if _, err := os.Stat(subDir); err != nil {
		t.Error("subdirectory was incorrectly removed")
	}
}

func TestScan_RenamesOnCollision(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	destDir := filepath.Join(root, "docs/pdf")
	touch(t, filepath.Join(destDir, "doc.pdf"))

	touch(t, filepath.Join(root, "doc.pdf"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	renamed := filepath.Join(destDir, "doc (1).pdf")
	if _, err := os.Stat(renamed); err != nil {
		t.Errorf("expected renamed file %s: %v", renamed, err)
	}
}

func TestScan_MultipleCollisionsIncrementSuffix(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	destDir := filepath.Join(root, "docs/pdf")
	touch(t, filepath.Join(destDir, "doc.pdf"))
	touch(t, filepath.Join(destDir, "doc (1).pdf"))

	touch(t, filepath.Join(root, "doc.pdf"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	renamed := filepath.Join(destDir, "doc (2).pdf")
	if _, err := os.Stat(renamed); err != nil {
		t.Errorf("expected %s: %v", renamed, err)
	}
}

func TestPoll_SkipsWhenMtimeUnchangedAndNoPending(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	tracker := newTestTracker(root, cfg)
	tracker.Poll()

	tracker.Poll()
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestScan_MovesMisplacedFileInDestFolder(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "docs/pdf", "x.png"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if !exists(filepath.Join(root, "images/png", "x.png")) {
		t.Error("misplaced .png should have moved to images/png")
	}
	if exists(filepath.Join(root, "docs/pdf", "x.png")) {
		t.Error("misplaced .png should be gone from docs/pdf")
	}
}

func TestScan_LeavesCorrectlyPlacedFile(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "docs/pdf", "ok.pdf"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if !exists(filepath.Join(root, "docs/pdf", "ok.pdf")) {
		t.Error("file already in its rule folder must not move")
	}
}

func TestScan_LeavesNonDestSubfolderAlone(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "project", "logo.png"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if !exists(filepath.Join(root, "project", "logo.png")) {
		t.Error("file in a non-destination subfolder must not move")
	}
}

func TestScan_LeavesNoRuleFileInDestFolder(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	touch(t, filepath.Join(root, "docs/pdf", "notes.xyz"))

	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()

	if !exists(filepath.Join(root, "docs/pdf", "notes.xyz")) {
		t.Error("file with no rule must stay put")
	}
}

func TestScan_ReloadMovesFilesAfterRuleEdit(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(t.TempDir(), "dotd.yaml")
	if err := os.WriteFile(p, []byte("docs/pdf: .pdf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := NewConfigForPath(p)

	touch(t, filepath.Join(root, "docs/pdf", "a.pdf"))
	tracker := newTestTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()
	if !exists(filepath.Join(root, "docs/pdf", "a.pdf")) {
		t.Fatal("a.pdf should be in place before the rule edit")
	}

	if err := os.WriteFile(p, []byte("papers: .pdf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tracker.Scan()
	tracker.Scan()

	if !exists(filepath.Join(root, "papers", "a.pdf")) {
		t.Error("a.pdf should have moved to papers/ after the rule edit")
	}
}

func TestPoll_DetectsChangeInDestFolder(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)

	if err := os.MkdirAll(filepath.Join(root, "docs/pdf"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "images/png"), 0o755); err != nil {
		t.Fatal(err)
	}
	tracker := newTestTracker(root, cfg)
	tracker.Poll()
	tracker.Poll()

	touch(t, filepath.Join(root, "docs/pdf", "x.png"))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(root, old, old); err != nil {
		t.Fatal(err)
	}
	tracker.Poll()
	tracker.Poll()

	if !exists(filepath.Join(root, "images/png", "x.png")) {
		t.Error("Poll should have noticed the change in docs/pdf and moved x.png")
	}
}

func TestScan_WaitsForMinAge(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)
	touch(t, filepath.Join(root, "new.pdf"))

	tracker := NewTracker(root, cfg)
	tracker.Scan()
	tracker.Scan()
	if _, err := os.Stat(filepath.Join(root, "new.pdf")); err != nil {
		t.Fatal("file younger than minAge was moved")
	}

	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(root, "new.pdf"), old, old); err != nil {
		t.Fatal(err)
	}
	tracker.Scan()
	tracker.Scan()
	if _, err := os.Stat(filepath.Join(root, "docs/pdf", "new.pdf")); err != nil {
		t.Fatalf("aged file was not moved: %v", err)
	}
}

func TestMove_NeverReplacesExistingFile(t *testing.T) {
	root := t.TempDir()
	tracker := newTestTracker(root, minimalCfg(t))
	dir := filepath.Join(root, "docs/pdf")
	touch(t, filepath.Join(dir, "a.pdf"))
	if err := os.WriteFile(filepath.Join(dir, "a.pdf"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, "a.pdf"))

	dest, err := tracker.move(filepath.Join(root, "a.pdf"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(dest) != "a (1).pdf" {
		t.Errorf("dest = %s, want a (1).pdf", dest)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.pdf")); string(b) != "original" {
		t.Error("existing file was overwritten")
	}
	if _, err := os.Stat(filepath.Join(root, "a.pdf")); err == nil {
		t.Error("source should be gone after the move")
	}
}

func TestPoll_ResumesWhenBrokenConfigIsFixed(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(t.TempDir(), "dotd.yaml")
	if err := os.WriteFile(p, []byte("docs: [.pdf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, "a.pdf"))
	tracker := newTestTracker(root, NewConfigForPath(p))
	tracker.Poll()
	tracker.Poll()
	if !exists(filepath.Join(root, "a.pdf")) {
		t.Fatal("file moved while the config was broken")
	}

	if err := os.WriteFile(p, []byte("docs: [.pdf]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tracker.Poll()
	tracker.Poll()
	if !exists(filepath.Join(root, "docs", "a.pdf")) {
		t.Error("file not moved after the config was fixed")
	}
}
