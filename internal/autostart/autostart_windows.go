package autostart

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// Install adds a login item and starts it.
func Install() (Result, error) {
	exe, err := program()
	if err != nil {
		return Result{}, err
	}
	// mainichigow.exe is the same program built without a console window.
	quiet := filepath.Join(filepath.Dir(exe), "mainichigow.exe")
	if _, err := os.Stat(quiet); err == nil {
		exe = quiet
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return Result{}, err
	}
	defer k.Close()
	if err := k.SetStringValue("Mainichigo", `"`+exe+`" run`); err != nil {
		return Result{}, err
	}
	const detachedProcess, newProcessGroup = 0x8, 0x200
	cmd := exec.Command(exe, "run")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | newProcessGroup, HideWindow: true}
	return Result{Did: "a login item in the registry", Started: true}, cmd.Start()
}

// Uninstall undoes Install. It reports whether there was anything to undo.
func Uninstall() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	err = k.DeleteValue("Mainichigo")
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
