//go:build unix && !darwin

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const unit = `[Unit]
Description=Mainichigo, a game of Go on your wallpaper
PartOf=graphical-session.target
After=graphical-session.target

[Service]
ExecStart=%s run
Restart=on-failure
RestartSec=5
Nice=10

[Install]
WantedBy=graphical-session.target
`

const entry = `[Desktop Entry]
Type=Application
Name=Mainichigo
Comment=A game of Go on your wallpaper
Exec=%s run
Terminal=false
NoDisplay=true
`

func paths() (service, desktop string, err error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "systemd", "user", "mainichigo.service"), filepath.Join(dir, "autostart", "mainichigo.desktop"), err
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// knowsDisplay reports whether user services get to see this session's display.
func knowsDisplay() bool {
	out, err := exec.Command("systemctl", "--user", "show-environment").Output()
	if err != nil {
		return false
	}
	for _, name := range []string{"WAYLAND_DISPLAY", "DISPLAY"} {
		if v := os.Getenv(name); v != "" {
			return strings.Contains("\n"+string(out), "\n"+name+"="+v+"\n")
		}
	}
	return false
}

// unitQuote writes a path the way systemd wants the program of ExecStart.
func unitQuote(path string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(path) + `"`
}

// entryQuote writes a path the way desktop entries want it in Exec. The
// backslashes are doubled because the file format takes one layer off first.
func entryQuote(path string) string {
	inner := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(path)
	return `"` + strings.NewReplacer(`\`, `\\`, `%`, `%%`).Replace(inner) + `"`
}

// Install sets up whichever mechanism this session honours.
func Install() (Result, error) {
	exe, err := program()
	if err != nil {
		return Result{}, err
	}
	service, desktop, err := paths()
	if err != nil {
		return Result{}, err
	}
	// A user service is best where the session announces itself to systemd:
	// it has a log, and it is restarted if it ever crashes.
	// But the service only finds the screen if the session has told systemd
	// where that is, and some do not.
	if systemctl("is-active", "--quiet", "graphical-session.target") == nil && knowsDisplay() {
		if err := write(service, fmt.Sprintf(unit, unitQuote(exe))); err != nil {
			return Result{}, err
		}
		if err := systemctl("daemon-reload"); err != nil {
			return Result{}, err
		}
		if err := systemctl("enable", "--now", "mainichigo.service"); err != nil {
			return Result{}, err
		}
		return Result{Did: "a systemd user service (" + service + ")", Started: true}, nil
	}
	if err := write(desktop, fmt.Sprintf(entry, entryQuote(exe))); err != nil {
		return Result{}, err
	}
	r := Result{Did: "a login entry (" + desktop + ")"}
	switch current := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")); {
	case strings.Contains(current, "hyprland"):
		r.Todo = "Hyprland does not read login entries. Have it run this when it starts:\n\n    " + exe + " run"
	case strings.Contains(current, "sway"), strings.Contains(current, "i3"), current == "":
		r.Todo = "Sway, i3 and most bare window managers do not read login entries. If yours does not, add this to its config:\n\n    exec " + exe + " run"
	}
	return r, nil
}

// Uninstall undoes Install. It reports whether there was anything to undo.
func Uninstall() (bool, error) {
	service, desktop, err := paths()
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(service); err == nil {
		if err := systemctl("disable", "--now", "mainichigo.service"); err != nil {
			return false, err
		}
		defer systemctl("daemon-reload")
	}
	return remove(service, desktop)
}
