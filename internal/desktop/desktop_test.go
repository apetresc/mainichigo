package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/sky"
)

const record = "(;SZ[9];B[ee];W[cc];B[gg])"

func frame(t *testing.T, style string, move int) render.Frame {
	t.Helper()
	g, err := goban.Load(record)
	if err != nil {
		t.Fatal(err)
	}
	st, err := render.Find(style)
	if err != nil {
		t.Fatal(err)
	}
	v, errs := st.Resolve()
	if errs != nil {
		t.Fatal(errs)
	}
	return render.Frame{Pos: g.At(move), Light: sky.Studio, Style: st, Values: v}
}

func readPicture(t *testing.T, path string) *image.RGBA {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), img, image.Point{}, draw.Src)
	return out
}

func want(f render.Frame, w, h int) []byte {
	c := render.NewCanvas(w, h, render.RGBA)
	c.Update(f)
	return c.Pix
}

func TestDetect(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("only one choice here")
	}
	for _, c := range []struct{ desktop, wayland, x, want string }{
		{"Hyprland", "wayland-1", ":0", "wayland"},
		{"sway", "wayland-1", "", "wayland"},
		{"", "wayland-1", ":0", "wayland"},
		{"", "", ":0", "x11"},
		{"i3", "", ":0", "x11"},
		{"GNOME", "wayland-0", ":0", "gnome"},
		{"ubuntu:GNOME", "", ":0", "gnome"},
		{"KDE", "wayland-0", ":0", "kde"},
		{"X-Cinnamon", "", ":0", "cinnamon"},
		{"XFCE", "", ":0", "xfce"},
		{"MATE", "", ":0", "mate"},
		{"", "", "", ""},
	} {
		env := map[string]string{"XDG_CURRENT_DESKTOP": c.desktop, "WAYLAND_DISPLAY": c.wayland, "DISPLAY": c.x}
		got, err := detect(func(k string) string { return env[k] })
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%+v: got %q, %v", c, got, err)
		}
	}
}

func TestFileBackend(t *testing.T) {
	for _, lossless := range []bool{true, false} {
		t.Run(fmt.Sprintf("png=%v", lossless), func(t *testing.T) { testFileBackend(t, lossless) })
	}
}

func testFileBackend(t *testing.T, lossless bool) {
	dir := t.TempDir()
	var set []string
	b := &fileBackend{
		dir: dir, log: t.Logf, png: lossless,
		size: func() (int, int, error) { return 200, 120, nil },
		set:  func(_ context.Context, path string) error { set = append(set, path); return nil },
	}
	for _, move := range []int{0, 1, 1, 2} {
		f := frame(t, "classic", move)
		if err := b.Show(t.Context(), f, time.Second); err != nil {
			t.Fatal(err)
		}
		got, want := readPicture(t, set[len(set)-1]).Pix, want(f, 200, 120)
		off := 0
		for i := range want {
			off += max(int(got[i])-int(want[i]), int(want[i])-int(got[i]))
		}
		if mean := float64(off) / float64(len(want)); lossless && off != 0 || mean > 4 {
			t.Errorf("move %d: the file is wrong, by %.1f on average", move, mean)
		}
	}
	if len(set) != 3 || set[0] == set[1] || set[1] == set[2] {
		t.Errorf("want three pictures under alternating names, got %v", set)
	}
}

func TestFailedPictureIsTriedAgain(t *testing.T) {
	calls, fail := 0, errors.New("not now")
	b := &fileBackend{
		dir: t.TempDir(), log: t.Logf,
		size: func() (int, int, error) { return 64, 40, nil },
		set:  func(context.Context, string) error { calls++; return fail },
	}
	f := frame(t, "classic", 1)
	if err := b.Show(t.Context(), f, 0); err == nil {
		t.Error("the failure was hidden")
	}
	fail = nil
	if err := b.Show(t.Context(), f, 0); err != nil || calls != 2 {
		t.Errorf("after a failure the desktop was asked %d times, %v", calls, err)
	}
}

func TestCommandBackend(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell")
	}
	dir := filepath.Join(t.TempDir(), "it's here")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	for _, line := range []string{`printf %s {} > "$OUT"`, `f() { printf %s "$1" > "$OUT"; }; f`} {
		t.Setenv("OUT", out)
		b, err := newCommand(Options{CacheDir: dir, Command: line, Log: t.Logf})
		if err != nil {
			t.Fatal(err)
		}
		b.(*fileBackend).size = func() (int, int, error) { return 64, 40, nil }
		if err := b.Show(t.Context(), frame(t, "classic", 1), 0); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(out)
		if !strings.HasPrefix(string(got), dir) || !strings.HasSuffix(string(got), ".png") {
			t.Errorf("%s: the command was given %q", line, got)
		}
	}
	if _, err := newCommand(Options{}); err == nil {
		t.Error("an empty command should be refused")
	}
}
