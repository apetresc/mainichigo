//go:build unix && !darwin

package desktop

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strings"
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
		return command(ctx, program, "--set-wallpaper", path, "--wallpaper-mode="+mode)
	}
}

// desktopDrawnBy returns an error if a program's desktop is not up. Tests
// replace it.
var desktopDrawnBy = func(program string) error {
	if program == "pcmanfm-qt" && os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil // Wayland does not let us look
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
