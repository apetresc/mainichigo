package desktop

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
)

// The tests run the way the program does, beside AppKit's event loop.
func TestMain(m *testing.M) {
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

func TestSpacesGetTheLatestPicture(t *testing.T) {
	dir := t.TempDir()
	name := func(s string) string { return filepath.Join(dir, "wallpaper-"+s+".png") }
	space, puts := "", 0 // what the Space in view has, and how often it changed
	b := newMac(Options{CacheDir: dir, Log: t.Logf},
		func(path string) error { space = path; puts++; return nil },
		func(path string) bool { return space == path })
	b.size = func() (int, int, error) { return 64, 40, nil }

	space = name("b")
	if b.switched(); puts != 0 {
		t.Error("changed the wallpaper before drawing one")
	}

	// It starts on a Space that still shows what an earlier run left there.
	home := space
	for move, want := range []string{"b2", "a", "b", "a"} {
		space, puts = home, 0
		if err := b.Show(t.Context(), frame(t, "classic", move), 0); err != nil {
			t.Fatal(err)
		}
		if home = space; home != name(want) || puts != 1 {
			t.Fatalf("move %d was put up as %s in %d steps, want %s in one", move, home, puts, want)
		}
		latest, err := os.ReadFile(b.path)
		if err != nil {
			t.Fatal(err)
		}
		// Whatever another Space shows, even an old picture under one of the
		// latest names, it gets the latest one under a name it did not have.
		for _, old := range []string{"a", "a2", "b", "b2", "other"} {
			space, puts = name(old), 0
			b.switched()
			got, err := os.ReadFile(space)
			if err != nil || !bytes.Equal(got, latest) || space == name(old) || puts != 1 {
				t.Errorf("after move %d a Space with %s got %s in %d steps (%v)", move, old, space, puts, err)
			}
		}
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
