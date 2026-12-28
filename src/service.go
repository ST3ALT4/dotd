package src

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
)

const unitName = "dotd.service"

// systemdAvailable reports whether systemctl is present on PATH, indicating
// this is a systemd-based system.
func systemdAvailable() bool {
	_, err := exec.LookPath("systemctl")
	return err == nil
}

// systemctl runs `systemctl --user <args...>`.
func systemctl(args ...string) error {
	cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return err
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

// systemdActive reports whether the dotd systemd user service is currently running.
func systemdActive() bool {
	return systemdAvailable() && systemctl("is-active", "--quiet", unitName) == nil
}

// unitPath returns the canonical location of the systemd user unit file:
// ~/.config/systemd/user/dotd.service.
func unitPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user", unitName), nil
}

// unitFile returns the systemd user unit that runs the binary at exe.
func unitFile(exe string) string {
	return fmt.Sprintf(`[Unit]
Description=dotd - Downloads organizer

[Service]
Type=simple
ExecStart=%s run
Restart=on-failure
RestartSec=3

[Install]
WantedBy=default.target
`, systemdQuote(exe))
}

// systemdQuote quotes s as one word of an ExecStart= line. systemd's rules
// differ from Go's: besides \ and ", "%" (unit specifiers) and "$" (variable
// expansion) must be doubled to be taken literally.
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)
	return `"` + r.Replace(s) + `"`
}

// Install registers dotd as a systemd user service that starts on boot,
// and starts it now.
func Install() error {
	if !systemdAvailable() {
		return errors.New("systemctl not found: autostart needs a systemd-based Linux")
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	if strings.Contains(exe, "go-build") || strings.HasPrefix(exe, os.TempDir()) {
		return errors.New("this looks like a `go run` binary; build a permanent one first:\n" +
			"  go build -o ~/.local/bin/dotd . && ~/.local/bin/dotd install")
	}

	// A manually started daemon would clash with the service on the lock file.
	if !systemdActive() {
		if _, ok := runningPID(lockFilePath()); ok {
			if err := Stop(); err != nil {
				return err
			}
		}
	}

	unit := unitFile(exe)

	up, err := unitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(up), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(up, []byte(unit), 0o644); err != nil {
		return err
	}

	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if err := systemctl("enable", "--now", unitName); err != nil {
		return err
	}
	fmt.Println("installed and started:", up)

	// User services normally start at login. Lingering makes them start at boot.
	if u, err := user.Current(); err == nil {
		if out, err := exec.Command("loginctl", "enable-linger", u.Username).CombinedOutput(); err != nil {
			fmt.Printf("note: could not enable lingering (%s)\n"+
				"      run `sudo loginctl enable-linger %s` to start at boot before you log in\n",
				strings.TrimSpace(string(out)), u.Username)
		}
	}
	return nil
}

// Uninstall stops the service, disables autostart and removes the unit file.
func Uninstall() error {
	if !systemdAvailable() {
		return errors.New("systemctl not found")
	}
	_ = systemctl("disable", "--now", unitName)

	up, err := unitPath()
	if err != nil {
		return err
	}
	if err := os.Remove(up); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = systemctl("daemon-reload")
	fmt.Println("autostart removed")
	return nil
}
