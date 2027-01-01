package autostart

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const label = "io.github.apetresc.mainichigo"

const agent = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + label + `</string>
	<key>ProgramArguments</key><array><string>%s</string><string>run</string></array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
	<key>LimitLoadToSessionType</key><string>Aqua</string>
	<key>ProcessType</key><string>Background</string>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`

func path() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), err
}

// logPath is where the launch agent's complaints go. macOS has nothing like
// the systemd journal that would keep them otherwise.
func logPath() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "Logs", "mainichigo.log"), err
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// Install adds a launch agent and starts it.
func Install() (Result, error) {
	exe, err := program()
	if err != nil {
		return Result{}, err
	}
	plist, err := path()
	if err != nil {
		return Result{}, err
	}
	log, err := logPath()
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		return Result{}, err
	}
	_ = exec.Command("launchctl", "bootout", domain()+"/"+label).Run() // an older copy, if any
	if err := write(plist, fmt.Sprintf(agent, escape(exe), escape(log))); err != nil {
		return Result{}, err
	}
	if out, err := exec.Command("launchctl", "bootstrap", domain(), plist).CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("launchctl: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return Result{Did: "a launch agent (" + plist + ")", Started: true}, nil
}

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Uninstall undoes Install. It reports whether there was anything to undo.
func Uninstall() (bool, error) {
	plist, err := path()
	if err != nil {
		return false, err
	}
	_ = exec.Command("launchctl", "bootout", domain()+"/"+label).Run()
	return remove(plist)
}
