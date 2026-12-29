package src

import (
	"fmt"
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

func fakeSystemctl(t *testing.T, exitCode int) (calls func() string) {
	t.Helper()
	bin := t.TempDir()
	callLog := filepath.Join(bin, "calls")
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\nexit %d\n", callLog, exitCode)
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return func() string {
		b, _ := os.ReadFile(callLog)
		return string(b)
	}
}

func installedUnit(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	up, err := unitPath()
	if err != nil {
		t.Fatal(err)
	}
	touch(t, up)
	return up
}

func TestEnableAndRestart(t *testing.T) {
	calls := fakeSystemctl(t, 0)
	if err := enableAndRestart(); err != nil {
		t.Fatal(err)
	}
	want := "--user daemon-reload\n--user enable dotd.service\n--user restart dotd.service\n"
	if got := calls(); got != want {
		t.Errorf("systemctl calls:\n%swant:\n%s", got, want)
	}
}

func TestUninstall(t *testing.T) {
	fakeSystemctl(t, 0)
	up := installedUnit(t)
	if err := Uninstall(); err != nil {
		t.Fatal(err)
	}
	if exists(up) {
		t.Error("the unit file was not removed")
	}
}

func TestUninstall_FailureIsReportedAndKeepsUnit(t *testing.T) {
	fakeSystemctl(t, 1)
	up := installedUnit(t)
	if err := Uninstall(); err == nil {
		t.Error("systemctl failed, but uninstall reported success")
	}
	if !exists(up) {
		t.Error("the unit file was removed although the service was not stopped")
	}
}
