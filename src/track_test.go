package src

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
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
	tr := NewTracker(context.Background(), root, cfg)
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
		"download.aria2",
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

func trackerWithMisplacedFileAfterPoll(t *testing.T, root string) *Tracker {
	t.Helper()
	for _, dir := range []string{"docs/pdf", "images/png"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tracker := newTestTracker(root, minimalCfg(t))
	tracker.Poll()
	touch(t, filepath.Join(root, "docs/pdf", "x.png"))
	return tracker
}

func TestPoll_ScansDestFoldersOnlyWhenRootChanges(t *testing.T) {
	root := t.TempDir()
	tracker := trackerWithMisplacedFileAfterPoll(t, root)

	tracker.Poll()
	tracker.Poll()
	if !exists(filepath.Join(root, "docs/pdf", "x.png")) {
		t.Fatal("Poll scanned docs/pdf although root had not changed")
	}

	waitForMtime()
	touch(t, filepath.Join(root, "notes.txt"))
	tracker.Poll()
	tracker.Poll()
	if !exists(filepath.Join(root, "images/png", "x.png")) {
		t.Error("Poll should scan docs/pdf and move x.png once root has changed")
	}
}

func TestScan_CoversDestFoldersWhenRootUnchanged(t *testing.T) {
	root := t.TempDir()
	tracker := trackerWithMisplacedFileAfterPoll(t, root)

	tracker.Scan()
	tracker.Poll()
	if !exists(filepath.Join(root, "images/png", "x.png")) {
		t.Error("a reload scan should move x.png without a change in root")
	}
}

func TestScan_WaitsForMinAge(t *testing.T) {
	root := t.TempDir()
	cfg := minimalCfg(t)
	touch(t, filepath.Join(root, "new.pdf"))

	tracker := NewTracker(t.Context(), root, cfg)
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

	dest, err := tracker.move(filepath.Join(root, "a.pdf"), dir, builtinDuplicateName)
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

func trackerWithConf(t *testing.T, root, conf string) *Tracker {
	t.Helper()
	p := filepath.Join(t.TempDir(), "dotd.yaml")
	if err := os.WriteFile(p, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	return newTestTracker(root, NewConfigForPath(p))
}

func TestScan_NamePatternMovesOutsideDownloads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "Downloads")
	touch(t, filepath.Join(root, "ACME Invoice 7.pdf"))
	touch(t, filepath.Join(root, "manual.pdf"))
	tracker := trackerWithConf(t, root, "docs: .pdf\n~/Documents/invoices: ['*invoice*.pdf']\n")
	tracker.Scan()
	tracker.Scan()

	if !exists(filepath.Join(home, "Documents", "invoices", "ACME Invoice 7.pdf")) {
		t.Error("invoice was not moved to ~/Documents/invoices")
	}
	if !exists(filepath.Join(root, "docs", "manual.pdf")) {
		t.Error("manual.pdf was not moved to docs")
	}
}

func TestScan_NeverTouchesFilesInOutsideFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "Downloads")
	touch(t, filepath.Join(root, "a.pdf"))
	personal := filepath.Join(home, "Documents", "photo.png")
	touch(t, personal)
	tracker := trackerWithConf(t, root, "~/Documents: .pdf\nimages: .png\n")
	for range 4 {
		tracker.Scan()
	}
	if !exists(personal) {
		t.Error("a personal file was moved out of ~/Documents")
	}
}

func TestScan_DestinationLinkedToDownloadsIsLeftAlone(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, "a.pdf"))
	tracker := trackerWithConf(t, root, link+": .pdf\n")
	for range 4 {
		tracker.Scan()
	}
	if !exists(filepath.Join(root, "a.pdf")) {
		t.Error("file was renamed although it is already in its destination")
	}
}

func TestMove_MissingDriveIsNotCreated(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, drives := t.TempDir(), t.TempDir()
	src := filepath.Join(root, "film.mkv")
	touch(t, src)
	tracker := newTestTracker(root, minimalCfg(t))

	if _, err := tracker.move(src, filepath.Join(drives, "usb", "movies"), builtinDuplicateName); err == nil {
		t.Error("expected an error for a missing drive")
	}
	if exists(filepath.Join(drives, "usb")) || !exists(src) {
		t.Error("the drive folder was created or the file was lost")
	}
	if _, err := tracker.move(src, filepath.Join(drives, "movies"), builtinDuplicateName); err != nil {
		t.Errorf("parent exists, so the move should work: %v", err)
	}
}

func dirOnOtherFilesystem(t *testing.T, root string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/dev/shm", "dotd-test-*")
	if err != nil {
		t.Skipf("no second filesystem: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	probe := filepath.Join(root, ".probe")
	touch(t, probe)
	defer os.Remove(probe)
	if err := os.Rename(probe, filepath.Join(dir, ".probe")); !errors.Is(err, syscall.EXDEV) {
		t.Skip("/dev/shm is on the same filesystem as the temp folder")
	}
	return dir
}

func TestMove_AcrossFilesystems(t *testing.T) {
	root := t.TempDir()
	dir := dirOnOtherFilesystem(t, root)
	src := filepath.Join(root, "a.sh")
	touch(t, src)
	modTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := errors.Join(os.Chmod(src, 0o750), os.Chtimes(src, modTime, modTime)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.sh"), []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	dest, err := newTestTracker(root, minimalCfg(t)).move(src, dir, builtinDuplicateName)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(dest) != "a (1).sh" || exists(src) {
		t.Errorf("dest = %s, source still there: %v", dest, exists(src))
	}
	if b, _ := os.ReadFile(dest); string(b) != "data" {
		t.Errorf("copied content = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.sh")); string(b) != "original" {
		t.Error("existing file was overwritten")
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o750 || !info.ModTime().Equal(modTime) {
		t.Errorf("mode %v, mtime %v were not preserved", info.Mode(), info.ModTime())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("leftover files: %v", entries)
	}
}

func TestMove_StopDuringCopyKeepsOriginal(t *testing.T) {
	root := t.TempDir()
	dir := dirOnOtherFilesystem(t, root)
	src := filepath.Join(root, "big.iso")
	touch(t, src)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := NewTracker(ctx, root, minimalCfg(t)).move(src, dir, builtinDuplicateName); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 || !exists(src) {
		t.Errorf("source kept: %v, leftovers: %v", exists(src), entries)
	}
}

func TestScan_StartsNoMoveOnceCancelled(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.pdf")
	touch(t, src)
	ctx, cancel := context.WithCancel(context.Background())
	tracker := newTestTracker(root, minimalCfg(t))
	tracker.ctx = ctx

	tracker.Scan()
	cancel()
	tracker.Scan()
	if !exists(src) {
		t.Error("a.pdf was moved after the context was cancelled")
	}
}

func TestScan_DuplicateNamePerFileType(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.pdf", "a.png", "invoice.pdf"} {
		touch(t, filepath.Join(root, name))
		touch(t, filepath.Join(root, "all", name))
	}
	tracker := trackerWithConf(t, root, `
.dotd:
  duplicate_name:
    .pdf: "{name}_{n}{ext}"
    "*invoice*": "{name}-copy{n}{ext}"
all: .pdf .png
`)
	tracker.Scan()
	tracker.Scan()
	for _, want := range []string{"a_1.pdf", "a (1).png", "invoice-copy1.pdf"} {
		if !exists(filepath.Join(root, "all", want)) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestScan_NeverMovesFilesOutOfLinkedFolder(t *testing.T) {
	root, documents := t.TempDir(), t.TempDir()
	personal := filepath.Join(documents, "photo.png")
	touch(t, personal)
	if err := os.Symlink(documents, filepath.Join(root, "docs")); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, "a.pdf"))
	tracker := trackerWithConf(t, root, "docs: .pdf\nimages: .png\n")
	for range 4 {
		tracker.Scan()
	}
	if !exists(personal) {
		t.Error("a personal file was moved out of a linked folder")
	}
	if !exists(filepath.Join(documents, "a.pdf")) {
		t.Error("a linked folder should still receive files")
	}
}

func TestScan_SortsDestFoldersWhenDownloadsIsALink(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Downloads")
	if err := os.Symlink(t.TempDir(), root); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, "docs/pdf", "x.png"))
	tracker := newTestTracker(root, minimalCfg(t))
	tracker.Scan()
	tracker.Scan()
	if !exists(filepath.Join(root, "images/png", "x.png")) {
		t.Error("x.png should have moved to images/png")
	}
}

func TestScan_WaitsForDownloadCompanion(t *testing.T) {
	for _, ext := range companionExts {
		root := t.TempDir()
		src := filepath.Join(root, "a.pdf")
		touch(t, src)
		touch(t, src+ext)
		tracker := newTestTracker(root, minimalCfg(t))
		tracker.Scan()
		tracker.Scan()
		if !exists(src) {
			t.Fatalf("a.pdf was moved while a.pdf%s existed", ext)
		}

		if err := os.Remove(src + ext); err != nil {
			t.Fatal(err)
		}
		tracker.Scan()
		tracker.Scan()
		if !exists(filepath.Join(root, "docs/pdf", "a.pdf")) {
			t.Errorf("a.pdf was not moved after a.pdf%s was gone", ext)
		}
	}
}

func TestPoll_MovesEmptyFileOnceItHasContent(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.pdf")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	tracker := newTestTracker(root, minimalCfg(t))
	for range 3 {
		tracker.Poll()
	}
	if !exists(src) {
		t.Fatal("an empty file was moved")
	}

	touch(t, src)
	tracker.Poll()
	tracker.Poll()
	if !exists(filepath.Join(root, "docs/pdf", "a.pdf")) {
		t.Error("a.pdf was not moved after its content arrived")
	}
}

func TestScan_StopsWatchingOldEmptyFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.pdf")
	if err := os.WriteFile(src, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * emptyFileWatchPeriod)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	tracker := newTestTracker(root, minimalCfg(t))
	tracker.Scan()
	tracker.Scan()
	if !exists(src) || len(tracker.pending) != 0 {
		t.Errorf("still there: %v, pending: %v", exists(src), tracker.pending)
	}
}

func TestPoll_WaitsForOpenWriterBeforeMovingToAnotherDrive(t *testing.T) {
	root := t.TempDir()
	dir := dirOnOtherFilesystem(t, root)
	src := filepath.Join(root, "big.iso")
	writer, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.WriteString("part1")
	tracker := trackerWithConf(t, root, dir+": .iso\n")
	for range 3 {
		tracker.Poll()
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 || !exists(src) {
		t.Fatalf("stalled download was touched: source kept %v, copies %v", exists(src), entries)
	}

	writer.WriteString("part2")
	writer.Close()
	tracker.Poll()
	tracker.Poll()
	if b, _ := os.ReadFile(filepath.Join(dir, "big.iso")); string(b) != "part1part2" {
		t.Errorf("moved content = %q, want the whole download", b)
	}
}

func TestRemoveIfUnchanged_KeepsReplacedFile(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.iso")
	touch(t, src)
	opened, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	original, err := opened.Stat()
	if err != nil {
		t.Fatal(err)
	}

	replacement := src + ".new"
	touch(t, replacement)
	if err := errors.Join(
		os.Chtimes(replacement, original.ModTime(), original.ModTime()),
		os.Rename(replacement, src),
	); err != nil {
		t.Fatal(err)
	}
	if err := removeIfUnchanged(src, opened, original); !errors.Is(err, errStillBeingWritten) {
		t.Errorf("err = %v, want errStillBeingWritten", err)
	}
	if !exists(src) {
		t.Error("the replacement file was deleted")
	}
}

func TestScan_DuplicateStaysWithItsOriginal(t *testing.T) {
	const rules = "scans: ['scan-????.pdf']\ntars: ['*.tar.gz']\npdf: .pdf\ngz: .gz\n"
	for options, want := range map[string][]string{
		"": {"scans/scan-0001 (1).pdf", "tars/a.tar (1).gz"},
		".dotd: {duplicate_name: {.pdf: '{name}_{n}{ext}'}}\n": {"scans/scan-0001_1.pdf", "tars/a.tar (1).gz"},
	} {
		root := t.TempDir()
		for _, name := range []string{"scan-0001.pdf", "a.tar.gz"} {
			touch(t, filepath.Join(root, name))
		}
		touch(t, filepath.Join(root, "scans", "scan-0001.pdf"))
		touch(t, filepath.Join(root, "tars", "a.tar.gz"))
		tracker := trackerWithConf(t, root, options+rules)
		for range 5 {
			tracker.Scan()
		}
		for _, path := range want {
			if !exists(filepath.Join(root, path)) {
				t.Errorf("options %q: missing %s", options, path)
			}
		}
	}
}

func TestMove_RemovesAbandonedCopies(t *testing.T) {
	root := t.TempDir()
	dir := dirOnOtherFilesystem(t, root)
	src := filepath.Join(root, "a.iso")
	touch(t, src)
	abandoned := filepath.Join(dir, tempCopyPrefix+"123")
	unrelated := filepath.Join(dir, ".dotd-notes")
	touch(t, abandoned)
	touch(t, unrelated)

	if _, err := newTestTracker(root, minimalCfg(t)).move(src, dir, builtinDuplicateName); err != nil {
		t.Fatal(err)
	}
	if exists(abandoned) || !exists(unrelated) {
		t.Errorf("abandoned copy still there: %v, unrelated file kept: %v", exists(abandoned), exists(unrelated))
	}
}

func TestPrepareFolders_ReportsBlockedDownloads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	touch(t, filepath.Join(home, "Downloads"))
	if _, _, err := prepareFolders(); err == nil {
		t.Error("Downloads is a file, but no error was reported")
	}
}
