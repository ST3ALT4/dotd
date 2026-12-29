package src

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestRotatingWriter_WritesData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.log")

	rw, err := newRotatingWriter(path, 1024)
	if err != nil {
		t.Fatalf("NewRotatingWriter: %v", err)
	}
	defer rw.Close()

	msg := "hello world\n"
	n, err := rw.Write([]byte(msg))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if n != len(msg) {
		t.Errorf("wrote %d bytes, want %d", n, len(msg))
	}

	rw.Close()
	data, _ := os.ReadFile(path)
	if string(data) != msg {
		t.Errorf("file content = %q, want %q", data, msg)
	}
}

func TestRotatingWriter_RotatesWhenLimitExceeded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rot.log")

	rw, err := newRotatingWriter(path, 10)
	if err != nil {
		t.Fatalf("NewRotatingWriter: %v", err)
	}
	defer rw.Close()

	first := []byte("1234567890")
	if _, err := rw.Write(first); err != nil {
		t.Fatalf("first Write: %v", err)
	}

	second := []byte("NEW\n")
	if _, err := rw.Write(second); err != nil {
		t.Fatalf("second Write: %v", err)
	}
	rw.Close()

	backup := path + ".1"
	bdata, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if !bytes.Equal(bdata, first) {
		t.Errorf("backup = %q, want %q", bdata, first)
	}

	adata, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("active log missing: %v", err)
	}
	if !bytes.Equal(adata, second) {
		t.Errorf("active log = %q, want %q", adata, second)
	}
}

func TestRotatingWriter_OverwritesPreviousBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rot.log")

	if err := os.WriteFile(path+".1", []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	rw, err := newRotatingWriter(path, 5)
	if err != nil {
		t.Fatalf("NewRotatingWriter: %v", err)
	}
	defer rw.Close()

	rw.Write([]byte("12345"))
	rw.Write([]byte("fresh\n"))
	rw.Close()

	bdata, _ := os.ReadFile(path + ".1")
	if strings.Contains(string(bdata), "stale") {
		t.Error("old backup was not replaced")
	}
}

func TestRotatingWriter_ConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "concurrent.log")

	rw, err := newRotatingWriter(path, 1<<20)
	if err != nil {
		t.Fatalf("NewRotatingWriter: %v", err)
	}
	defer rw.Close()

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = rw.Write([]byte("line\n"))
		}()
	}
	wg.Wait()

}

func TestRotatingWriter_SeedsExistingSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "big.log")

	existing := bytes.Repeat([]byte("x"), 20)
	if err := os.WriteFile(path, existing, 0o644); err != nil {
		t.Fatal(err)
	}

	rw, err := newRotatingWriter(path, 20)
	if err != nil {
		t.Fatalf("NewRotatingWriter: %v", err)
	}
	defer rw.Close()

	rw.Write([]byte("trigger\n"))
	rw.Close()

	bdata, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("backup not created: %v", err)
	}
	if !bytes.Equal(bdata, existing) {
		t.Errorf("backup = %q, want pre-existing content", bdata)
	}
}
