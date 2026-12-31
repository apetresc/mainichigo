package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
)

// TestMainEndsAfterLogout runs this program again as one that is still going
// when the user logs out.
func TestMainEndsAfterLogout(t *testing.T) {
	if err := onMain(func() error { return nil }); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), "MAINICHIGO_TEST_LOGOUT=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("did not end by itself: %v\n%s", err, out)
	}
}

func logOut() error {
	err := onMain(func() error { return nil })
	appkit.session = func() uintptr { return 0 }
	return err
}

// The tests run the way the program does, beside AppKit's event loop.
func TestMain(m *testing.M) {
	if os.Getenv("MAINICHIGO_TEST_LOGOUT") != "" {
		if err := Main(logOut); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	code := 0
	Main(func() error { code = m.Run(); return nil })
	os.Exit(code)
}

func TestMainReturnsTheError(t *testing.T) {
	want := errors.New("no")
	if err := onMain(func() error { return want }); err != want {
		t.Errorf("onMain gave %v, want %v", err, want)
	}
}

// fakeSpaces copies how macOS 27 treats wallpapers: it loads a name once and
// keeps that for as long as any Space has it.
type fakeSpaces struct {
	has    []string // by Space
	view   int
	loaded map[string][]byte
}

func (m *fakeSpaces) put(path string) error {
	if m.loaded[path] == nil {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		m.loaded[path] = data
	}
	m.has[m.view] = path
	for name := range m.loaded {
		if !slices.Contains(m.has, name) {
			delete(m.loaded, name)
		}
	}
	return nil
}

func (m *fakeSpaces) inUse() (map[string]bool, error) {
	names := map[string]bool{}
	for _, path := range m.has {
		names[filepath.Base(path)] = true
	}
	return names, nil
}

func TestSpacesGetTheLatestPicture(t *testing.T) {
	const spaces = 4
	dir := t.TempDir()
	mac := &fakeSpaces{has: make([]string, spaces), loaded: map[string][]byte{}}
	start := func() *macBackend {
		b := newMac(Options{CacheDir: dir, Log: t.Logf}, mac.put, mac.inUse)
		b.size = func() (int, int, error) { return 64, 40, nil }
		b.switched() // nothing is drawn yet, so this must do nothing
		return b
	}
	for _, old := range []string{"wallpaper-a.png", "wallpaper-b.png", "today.json"} { // from version 1.1.0
		if err := os.WriteFile(filepath.Join(dir, old), []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mac.has[3] = filepath.Join(dir, "wallpaper-b.png")
	b := start()
	random := rand.New(rand.NewPCG(1, 2))
	for step := range 400 {
		move := step % 9
		switch n := random.IntN(20); {
		case step == 0 || n < 8:
			if err := b.Show(t.Context(), frame(t, "classic", move), 0); err != nil {
				t.Fatal(err)
			}
		case n == 8: // a restart
			b = start()
			if err := b.Show(t.Context(), frame(t, "classic", move), 0); err != nil {
				t.Fatal(err)
			}
		default:
			mac.view = random.IntN(spaces)
			b.switched()
		}
		want, err := os.ReadFile(b.path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(mac.loaded[mac.has[mac.view]], want) {
			t.Fatalf("step %d: Space %d shows an old picture, as %s", step, mac.view, filepath.Base(mac.has[mac.view]))
		}
		for _, path := range mac.has {
			if _, err := os.Stat(path); path != "" && err != nil {
				t.Fatalf("step %d: deleted a picture that a Space has: %v", step, err)
			}
		}
	}
	// Settle on one Space, and visit the others.
	for move := range 3 {
		if err := b.Show(t.Context(), frame(t, "classic", move%2), 0); err != nil {
			t.Fatal(err)
		}
		for mac.view = range spaces {
			b.switched()
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) > 4 || !slices.Contains(files, filepath.Join(dir, "today.json")) {
		t.Errorf("left with %q", files)
	}
}

func TestPicturesTakeTurnsWithoutTheList(t *testing.T) {
	b := newMac(Options{CacheDir: t.TempDir(), Log: t.Logf}, func(string) error { return nil },
		func() (map[string]bool, error) { return nil, errors.New("not here") })
	b.size = func() (int, int, error) { return 64, 40, nil }
	last := ""
	for move := range 5 {
		if err := b.Show(t.Context(), frame(t, "classic", move%2), 0); err != nil {
			t.Fatal(err)
		}
		if b.path == last {
			t.Errorf("move %d kept the name %s", move, last)
		}
		last = b.path
	}
}

// This sends the notification itself. A test cannot switch Spaces, and code
// that passed a test like this has missed the real thing before, so try that
// by hand after a change here.
func TestWatchSpaces(t *testing.T) {
	heard := make(chan bool, 10)
	var stop func()
	post := func() error {
		center := class("NSWorkspace").Send(sel("sharedWorkspace")).Send(sel("notificationCenter"))
		center.Send(sel("postNotificationName:object:"), nsString("NSWorkspaceActiveSpaceDidChangeNotification"), objc.ID(0))
		return nil
	}
	if err := onMain(func() error { stop = watchSpaces(func() { heard <- true }); return post() }); err != nil {
		t.Skip(err)
	}
	select {
	case <-heard:
	case <-time.After(10 * time.Second):
		t.Error("the notification never arrived")
	}
	onMain(func() error { stop(); return post() })
	select {
	case <-heard:
		t.Error("still listening after being told to stop")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestScreenSize(t *testing.T) {
	w, h, err := ScreenSize()
	if err != nil {
		t.Skip(err)
	}
	if w < 640 || h < 480 {
		t.Errorf("the screen is said to be %dx%d", w, h)
	}
	t.Logf("%dx%d", w, h)
}
