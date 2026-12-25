// Package autostart makes the wallpaper start by itself at login.
package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Result says what was done, in words for the user.
type Result struct {
	Did     string // what was set up
	Started bool   // it is already running now
	Todo    string // something only the user can do, if anything
}

// program returns the path to run at login. Tests replace it.
var program = func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", err
	}
	if strings.Contains(path, "go-build") {
		return "", fmt.Errorf("%s is a temporary build; install the program somewhere permanent first", path)
	}
	return path, nil
}

func write(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

func remove(paths ...string) (bool, error) {
	any := false
	for _, p := range paths {
		err := os.Remove(p)
		if err == nil {
			any = true
		} else if !os.IsNotExist(err) {
			return any, err
		}
	}
	return any, nil
}
