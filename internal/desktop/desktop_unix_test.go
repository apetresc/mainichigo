//go:build unix && !darwin

package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/render"
)

// Stand-ins for each desktop's own tool record how they were called.
func TestDesktopsAreAskedCorrectly(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	for name, script := range map[string]string{
		"gsettings":                   `echo "gsettings $*" >> "$LOG"`,
		"plasma-apply-wallpaperimage": `echo "plasma $*" >> "$LOG"`,
		"pcmanfm":                     `echo "pcmanfm $*" >> "$LOG"`,
		"pcmanfm-qt":                  `echo "pcmanfm-qt $*" >> "$LOG"`,
		"xfconf-query": `case "$*" in
*-l) printf '/backdrop/screen0/monitoreDP-1/workspace0/last-image\n/backdrop/screen0/monitoreDP-1/workspace0/image-style\n' ;;
*) echo "xfconf $*" >> "$LOG" ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("LOG", log)
	t.Setenv("WAYLAND_DISPLAY", "") // these are the ways of X11
	cache := filepath.Join(dir, "a b")
	up := desktopDrawnBy
	defer func() { desktopDrawnBy = up }()
	desktopDrawnBy = func(string) error { return nil }
	for name, lines := range map[string][]string{
		"gnome": {
			"gsettings set org.gnome.desktop.background picture-options zoom",
			"gsettings set org.gnome.desktop.background picture-uri file://" + dir + "/a%20b/wallpaper-b.jpg",
			"gsettings set org.gnome.desktop.background picture-uri-dark file://" + dir + "/a%20b/wallpaper-b.jpg",
		},
		"cinnamon": {
			"gsettings set org.cinnamon.desktop.background picture-options zoom",
			"gsettings set org.cinnamon.desktop.background picture-uri file://" + dir + "/a%20b/wallpaper-b.jpg",
		},
		"mate": {
			"gsettings set org.mate.background picture-options zoom",
			"gsettings set org.mate.background picture-filename " + dir + "/a b/wallpaper-b.jpg",
		},
		"kde":  {"plasma " + dir + "/a b/wallpaper-b.jpg"},
		"xfce": {"xfconf -c xfce4-desktop -p /backdrop/screen0/monitoreDP-1/workspace0/last-image -s " + dir + "/a b/wallpaper-b.jpg"},
		"lxde": {"pcmanfm --set-wallpaper " + dir + "/a b/wallpaper-b.jpg --wallpaper-mode=crop"},
		"lxqt": {"pcmanfm-qt --set-wallpaper " + dir + "/a b/wallpaper-b.jpg --wallpaper-mode=zoom"},
	} {
		os.Remove(log)
		os.RemoveAll(cache) // the names depend on what is there
		if err := os.Mkdir(cache, 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := methods[name](Options{CacheDir: cache, Log: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		b.(*fileBackend).size = func() (int, int, error) { return 64, 40, nil }
		if err := b.Show(t.Context(), frame(t, "classic", 1), 0); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		got, _ := os.ReadFile(log)
		if want := strings.Join(lines, "\n") + "\n"; string(got) != want {
			t.Errorf("%s was asked:\n%swant:\n%s", name, got, want)
		}
	}
}

// Neither file manager may be asked while it is not drawing the desktop.
func TestPcmanfmIsLeftAloneWithoutADesktop(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	for _, name := range []string{"pcmanfm", "pcmanfm-qt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	up := desktopDrawnBy
	defer func() { desktopDrawnBy = up }()
	desktopDrawnBy = func(string) error { return errors.New("not yet") }
	for _, name := range []string{"lxde", "lxqt"} {
		b, err := methods[name](Options{CacheDir: dir, Log: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		b.(*fileBackend).size = func() (int, int, error) { return 64, 40, nil }
		if err := b.Show(t.Context(), frame(t, "classic", 1), 0); err == nil {
			t.Errorf("%s: the missing desktop was not reported", name)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Errorf("%s: the program was run anyway", name)
		}
	}
}

// On Wayland the only sign that pcmanfm-qt did as asked is in its settings.
func TestPcmanfmQtIsCheckedOnWayland(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	settings := filepath.Join(dir, "pcmanfm-qt", "lxqt", "settings.conf")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what, script string
		ok           bool
	}{
		{"saved", `printf '[Desktop]\nWallpaper=%s\nWallpaperMode=zoom\n' "$2" > "$SETTINGS"`, true},
		{"saved with quotes", `printf '[Desktop]\nWallpaper="%s"\n' "$2" > "$SETTINGS"`, true},
		{"ignored", `:`, false},
		{"another picture", `printf '[Desktop]\nWallpaper=/a/b.jpg\n' > "$SETTINGS"`, false},
		{"saved long ago", `printf '[Desktop]\nWallpaper=%s\n' "$2" > "$SETTINGS"; touch -d '1 hour ago' "$SETTINGS"`, false},
	} {
		os.Remove(settings)
		t.Setenv("SETTINGS", settings)
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "pcmanfm-qt"), []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
		err := setPcmanfm("pcmanfm-qt", "zoom")(t.Context(), "/c d/wallpaper-b.jpg")
		if (err == nil) != c.ok {
			t.Errorf("%s: got %v", c.what, err)
		}
	}
}

// TestPcmanfm runs the real file managers of LXDE and LXQt on an X server that
// has no screen, though not the rest of those desktops. It needs Xvfb,
// openbox, dbus-daemon, pcmanfm, pcmanfm-qt and ImageMagick, so it only
// runs when asked: MAINICHIGO_DESKTOP=1.
func TestPcmanfm(t *testing.T) {
	if os.Getenv("MAINICHIGO_DESKTOP") == "" {
		t.Skip("set MAINICHIGO_DESKTOP=1 to run this")
	}
	for i, c := range []struct{ method, program, profile string }{
		{"lxde", "pcmanfm", "LXDE"},
		{"lxqt", "pcmanfm-qt", "lxqt"},
	} {
		t.Run(c.method, func(t *testing.T) {
			dir := t.TempDir()
			for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"} {
				d := filepath.Join(dir, k)
				if err := os.Mkdir(d, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv(k, d)
			}
			t.Setenv("WAYLAND_DISPLAY", "")
			t.Setenv("QT_QPA_PLATFORM", "xcb") // some sessions insist on Wayland
			t.Setenv("GDK_BACKEND", "x11")
			t.Setenv("DISPLAY", fmt.Sprintf(":%d", 90+i))
			start := func(name string, args ...string) {
				cmd := exec.Command(name, args...)
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
			}
			// Without -noreset the server starts over when its last client leaves,
			// which is us looking, and takes openbox with it.
			start("Xvfb", os.Getenv("DISPLAY"), "-noreset", "-screen", "0", "640x400x24")
			eventually(t, "Xvfb starts", func() bool { _, _, err := xScreen(); return err == nil })
			start("openbox")

			// The requests must reach the same bus as the desktop.
			bus := "unix:path=" + filepath.Join(dir, "bus")
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus)
			start("dbus-daemon", "--session", "--nofork", "--address="+bus)
			eventually(t, "the bus starts", func() bool { _, err := os.Stat(filepath.Join(dir, "bus")); return err == nil })

			open := func() Backend {
				b, err := methods[c.method](Options{CacheDir: dir, Log: t.Logf})
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			b := open()
			if err := b.Show(t.Context(), frame(t, "classic", 0), 0); err == nil {
				t.Error("nothing was said about the missing desktop")
			}
			start(c.program, "--desktop", "--profile="+c.profile)
			eventually(t, "the desktop is up", func() bool { return desktopDrawnBy(c.program) == nil })

			shot := filepath.Join(dir, "shot.png")
			for j, style := range []string{"classic", "ink", "relief", "classic"} {
				if j > 0 {
					b = open() // as after a restart
				}
				f := frame(t, style, j)
				if err := b.Show(t.Context(), f, 0); err != nil {
					t.Fatal(err)
				}
				eventually(t, fmt.Sprintf("picture %d appears", j), func() bool {
					if out, err := exec.Command("import", "-window", "root", shot).CombinedOutput(); err != nil {
						t.Logf("import: %v: %s", err, out)
						return false
					}
					return meanError(readPicture(t, shot).Pix, want(f, 640, 400)) < 4 // it was a JPEG
				})
			}
		})
	}
}

// TestWayland runs the real thing against a Sway that has no screen. It needs
// sway and grim, so it only runs when asked: MAINICHIGO_DESKTOP=1.
func TestWayland(t *testing.T) {
	if os.Getenv("MAINICHIGO_DESKTOP") == "" {
		t.Skip("set MAINICHIGO_DESKTOP=1 to run this")
	}
	dir, err := os.MkdirTemp("", "mg") // socket paths must be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	conf := filepath.Join(dir, "conf")
	if err := os.WriteFile(conf, []byte("output HEADLESS-1 resolution 1000x600 scale 1.25\nxwayland disable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WLR_BACKENDS", "headless")
	t.Setenv("WLR_LIBINPUT_NO_DEVICES", "1")
	t.Setenv("WLR_RENDERER", "pixman")
	t.Setenv("SWAYSOCK", filepath.Join(dir, "ipc"))
	for _, k := range []string{"WAYLAND_DISPLAY", "DISPLAY"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	sway := exec.Command("sway", "-c", conf)
	if err := sway.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sway.Process.Kill(); _ = sway.Wait() }()
	eventually(t, "sway starts", func() bool {
		_, err := os.Stat(filepath.Join(dir, "wayland-1"))
		return err == nil
	})
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")

	b, err := newWayland(Options{Log: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	shot := filepath.Join(dir, "shot.png")
	shows := func(output string, f render.Frame) func() bool {
		return func() bool {
			if out, err := exec.Command("grim", "-o", output, shot).CombinedOutput(); err != nil {
				t.Logf("grim: %v: %s", err, out)
				return false
			}
			got := readPicture(t, shot)
			return bytes.Equal(got.Pix, want(f, got.Rect.Dx(), got.Rect.Dy()))
		}
	}
	for i, style := range []string{"classic", "classic", "ink", "relief", "relief"} {
		f := frame(t, style, i%4)
		if err := b.Show(t.Context(), f, 150*time.Millisecond); err != nil {
			t.Fatal(err)
		}
		eventually(t, fmt.Sprintf("frame %d appears", i), shows("HEADLESS-1", f))
	}
	last := frame(t, "relief", 0)
	for _, args := range [][]string{{"create_output"}, {"output", "HEADLESS-2", "resolution", "640x480"}} {
		if out, err := exec.Command("swaymsg", args...).CombinedOutput(); err != nil {
			t.Fatalf("swaymsg: %v: %s", err, out)
		}
	}
	eventually(t, "a new screen is painted", shows("HEADLESS-2", last))

	_ = sway.Process.Kill()
	select {
	case <-b.Gone():
	case <-time.After(5 * time.Second):
		t.Error("the end of the compositor went unnoticed")
	}
	_ = b.Close()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(40 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long until %s", what)
}
