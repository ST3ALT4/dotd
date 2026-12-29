package src

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSystemdQuote(t *testing.T) {
	cases := map[string]string{
		`/usr/bin/dotd`:     `"/usr/bin/dotd"`,
		`/opt/my apps/dotd`: `"/opt/my apps/dotd"`,
		`/opt/100%/dotd`:    `"/opt/100%%/dotd"`,
		`/opt/$HOME/dotd`:   `"/opt/$$HOME/dotd"`,
		`/opt/a"b\c/dotd`:   `"/opt/a\"b\\c/dotd"`,
	}
	for in, want := range cases {
		if got := systemdQuote(in); got != want {
			t.Errorf("systemdQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestUnitFile(t *testing.T) {
	u := unitFile("/home/u/.local/bin/dotd")
	for _, want := range []string{
		`ExecStart="/home/u/.local/bin/dotd" run`,
		"Restart=on-failure",
		"WantedBy=default.target",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit missing %q:\n%s", want, u)
		}
	}
}

func TestLockAndRunningPID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dotd.lock")
	if _, ok := runningPID(path); ok {
		t.Fatal("no lock file yet, but a daemon was reported")
	}

	lock, err := acquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireLock(path); err == nil {
		t.Error("second acquireLock succeeded while the lock was held")
	}
	if pid, ok := runningPID(path); !ok || pid != os.Getpid() {
		t.Errorf("runningPID = (%d, %v), want (%d, true)", pid, ok, os.Getpid())
	}

	lock.Close()
	if _, ok := runningPID(path); ok {
		t.Error("lock released, but a daemon was still reported")
	}
}

func TestWaitForDaemonExit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dotd.lock")
	lock, err := acquireLock(path)
	if err != nil {
		t.Fatal(err)
	}

	const heldFor = 100 * time.Millisecond
	start := time.Now()
	time.AfterFunc(heldFor, func() { lock.Close() })
	if err := waitForDaemonExit(path); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited < heldFor {
		t.Errorf("wait returned after %s, before the lock was released", waited)
	}
}
