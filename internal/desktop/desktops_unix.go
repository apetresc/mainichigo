//go:build unix && !darwin

package desktop

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Full desktop environments own their background and are asked to change it.

func init() {
	methods["gnome"] = asked(func(ctx context.Context, path string) error {
		const schema = "org.gnome.desktop.background"
		uri := (&url.URL{Scheme: "file", Path: path}).String()
		return errors.Join(
			command(ctx, "gsettings", "set", schema, "picture-options", "zoom"),
			command(ctx, "gsettings", "set", schema, "picture-uri", uri),
			command(ctx, "gsettings", "set", schema, "picture-uri-dark", uri),
		)
	})
	methods["cinnamon"] = asked(func(ctx context.Context, path string) error {
		const schema = "org.cinnamon.desktop.background"
		return errors.Join(
			command(ctx, "gsettings", "set", schema, "picture-options", "zoom"),
			command(ctx, "gsettings", "set", schema, "picture-uri", (&url.URL{Scheme: "file", Path: path}).String()),
		)
	})
	methods["mate"] = asked(func(ctx context.Context, path string) error {
		return errors.Join(
			command(ctx, "gsettings", "set", "org.mate.background", "picture-options", "zoom"),
			command(ctx, "gsettings", "set", "org.mate.background", "picture-filename", path),
		)
	})
	methods["kde"] = asked(func(ctx context.Context, path string) error {
		return command(ctx, "plasma-apply-wallpaperimage", path)
	})
	methods["xfce"] = asked(setXfce)
	// The two file managers have different names for filling the screen, and
	// quietly ignore one they do not know.
	methods["lxde"] = asked(setPcmanfm("pcmanfm", "crop"))
	methods["lxqt"] = asked(setPcmanfm("pcmanfm-qt", "zoom"))
}

func asked(set func(context.Context, string) error) func(Options) (Backend, error) {
	return func(o Options) (Backend, error) {
		return &fileBackend{dir: o.CacheDir, size: ScreenSize, set: set, log: o.Log, odd: lastWasOdd(o.CacheDir)}, nil
	}
}

// setPcmanfm asks the file manager that draws the desktop on LXDE or LXQt.
func setPcmanfm(program, mode string) func(context.Context, string) error {
	return func(ctx context.Context, path string) error {
		// Without a desktop to change, pcmanfm puts up an error box and waits
		// for someone to close it, and pcmanfm-qt does nothing but says all is
		// well. At login we may well be here before they are.
		if err := desktopDrawnBy(program); err != nil {
			return err
		}
		asked := time.Now()
		if err := command(ctx, program, "--set-wallpaper", path, "--wallpaper-mode="+mode); err != nil {
			return err
		}
		if program == "pcmanfm-qt" && os.Getenv("WAYLAND_DISPLAY") != "" && !keptByPcmanfmQt(path, asked) {
			return errors.New("pcmanfm-qt is not showing a desktop")
		}
		return nil
	}
}

// keptByPcmanfmQt reports whether pcmanfm-qt has saved a picture as its
// wallpaper since a given time. It does so only if it put it on a desktop.
func keptByPcmanfmQt(path string, since time.Time) bool {
	dir, err := os.UserConfigDir()
	if err != nil {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(dir, "pcmanfm-qt", "*", "settings.conf"))
	for _, f := range files {
		// Files are dated by a clock that can be a little behind.
		if info, err := os.Stat(f); err != nil || info.ModTime().Before(since.Add(-time.Second)) {
			continue
		}
		data, _ := os.ReadFile(f)
		for line := range strings.Lines(string(data)) {
			// Only the end, as unusual characters in the folder are escaped.
			if strings.HasPrefix(line, "Wallpaper=") && strings.HasSuffix(strings.TrimRight(line, "\"\r\n"), "/"+filepath.Base(path)) {
				return true
			}
		}
	}
	return false
}

// desktopDrawnBy returns an error if a program's desktop is not up. Tests
// replace it.
var desktopDrawnBy = func(program string) error {
	if program == "pcmanfm-qt" && os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil // Wayland does not let us look, so we check afterwards
	}
	return xDesktop(program)
}

// setXfce changes the picture of every monitor and workspace Xfce knows about.
func setXfce(ctx context.Context, path string) error {
	out, err := exec.CommandContext(ctx, "xfconf-query", "-c", "xfce4-desktop", "-l").Output()
	if err != nil {
		return err
	}
	found := false
	for _, p := range strings.Fields(string(out)) {
		if strings.HasSuffix(p, "/last-image") {
			found = true
			if err := command(ctx, "xfconf-query", "-c", "xfce4-desktop", "-p", p, "-s", path); err != nil {
				return err
			}
		}
	}
	if !found {
		return errors.New("xfce4-desktop has no backdrop settings yet; change the wallpaper once by hand first")
	}
	return nil
}

// ScreenSize returns the size of the largest screen in physical pixels.
func ScreenSize() (int, int, error) {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if w, h, err := waylandScreen(); err == nil {
			return w, h, nil
		}
	}
	return xScreen()
}
