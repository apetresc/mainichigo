//go:build unix && !darwin

package desktop

import (
	"bytes"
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
	cache := filepath.Join(dir, "a b")
	if err := os.Mkdir(cache, 0o755); err != nil {
		t.Fatal(err)
	}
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
	} {
		os.Remove(log)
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
