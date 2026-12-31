//go:build unix && !darwin

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Systemd's own checker gets to say whether the unit is good, even for a
// program in an awkward place.
func TestUnit(t *testing.T) {
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("needs systemd-analyze")
	}
	// Without a login session this is unset, and systemd-analyze gives up
	// before it reads the unit. Any value will do.
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "my 100% $HOME")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "mainichigo")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mainichigo.service")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(unit, unitQuote(exe))), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("systemd-analyze", "--user", "verify", path).CombinedOutput(); err != nil || strings.Contains(string(out), "mainichigo") {
		t.Errorf("%v: %s", err, out)
	}
}

func TestLoginEntryWithoutSystemd(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_CURRENT_DESKTOP", "sway")
	real := program
	defer func() { program = real }()
	program = func() (string, error) { return `/opt/50% $off/mainichigo`, nil }
	r, err := Install()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "autostart", "mainichigo.desktop"))
	if want := `Exec="/opt/50%% \\$off/mainichigo" run`; err != nil || !strings.Contains(string(got), want) {
		t.Errorf("want %s in:\n%s", want, got)
	}
	if r.Started || !strings.Contains(r.Todo, "exec ") {
		t.Errorf("got %+v", r)
	}
	if did, err := Uninstall(); !did || err != nil {
		t.Errorf("uninstall: %v %v", did, err)
	}
	if did, err := Uninstall(); did || err != nil {
		t.Errorf("a second uninstall: %v %v", did, err)
	}
}
