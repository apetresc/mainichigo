// Package desktop puts pictures behind the windows of many kinds of desktop.
package desktop

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/apetresc/mainichigo/internal/render"
)

// Backend is one way of showing a wallpaper.
type Backend interface {
	// Show puts a frame on every screen. A backend that can animate takes
	// about fade to do it, and returns without waiting for that.
	Show(ctx context.Context, f render.Frame, fade time.Duration) error

	// Gone is closed if the desktop disappears. It may be nil.
	Gone() <-chan struct{}

	Close() error
}

// Options are the parts of the configuration that backends care about.
type Options struct {
	CacheDir  string
	Command   string // for the command backend
	AllSpaces bool   // for the macos backend
	Log       func(format string, args ...any)
}

// methods is filled in by the files for each platform.
var methods = map[string]func(Options) (Backend, error){
	"command": newCommand,
	"none":    func(Options) (Backend, error) { return none{}, nil },
}

// Open starts a backend by name; "auto" and "" pick one. It returns the name
// of the one it chose.
func Open(name string, o Options) (string, Backend, error) {
	if name == "" || name == "auto" {
		var err error
		if name, err = detect(os.Getenv); err != nil {
			return "", nil, err
		}
	}
	open, ok := methods[name]
	if !ok {
		names := make([]string, 0, len(methods))
		for n := range methods {
			names = append(names, n)
		}
		sort.Strings(names)
		return name, nil, fmt.Errorf("output method %q is not available here (have %s)", name, strings.Join(names, ", "))
	}
	b, err := open(o)
	return name, b, err
}

// detect works out which desktop is running.
func detect(env func(string) string) (string, error) {
	switch runtime.GOOS {
	case "windows":
		return "windows", nil
	case "darwin":
		return "macos", nil
	}
	// Full desktops draw their own background on top of everything else, so
	// they have to be asked; bare window managers leave the space free.
	for _, name := range strings.Split(strings.ToLower(env("XDG_CURRENT_DESKTOP")), ":") {
		switch name {
		case "gnome", "unity", "budgie", "pantheon", "ubuntu":
			return "gnome", nil
		case "x-cinnamon", "cinnamon":
			return "cinnamon", nil
		case "mate":
			return "mate", nil
		case "kde":
			return "kde", nil
		case "xfce":
			return "xfce", nil
		case "lxde":
			return "lxde", nil
		case "lxqt":
			return "lxqt", nil
		}
	}
	switch {
	case env("WAYLAND_DISPLAY") != "":
		return "wayland", nil
	case env("DISPLAY") != "":
		return "x11", nil
	}
	return "", fmt.Errorf("no desktop found: neither WAYLAND_DISPLAY nor DISPLAY is set")
}

type none struct{}

func (none) Show(context.Context, render.Frame, time.Duration) error { return nil }
func (none) Gone() <-chan struct{}                                   { return nil }
func (none) Close() error                                            { return nil }
