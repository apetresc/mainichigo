package desktop

import (
	"context"
	"testing"
	"time"
)

func TestSpacesGetTheLatestPicture(t *testing.T) {
	set := make(chan string, 10)
	var switched func()
	ready := make(chan struct{})
	b := newMac(Options{CacheDir: t.TempDir(), Log: t.Logf},
		func(_ context.Context, path string) error { set <- path; return nil },
		func(ctx context.Context, f func()) error {
			switched = f
			close(ready)
			<-ctx.Done()
			return ctx.Err()
		})
	b.size = func() (int, int, error) { return 64, 40, nil }
	<-ready
	next := func() string {
		t.Helper()
		select {
		case p := <-set:
			return p
		case <-time.After(10 * time.Second):
			t.Fatal("the wallpaper was not set")
			return ""
		}
	}

	last := ""
	for move := range 4 {
		if err := b.Show(t.Context(), frame(t, "classic", move), 0); err != nil {
			t.Fatal(err)
		}
		path := next()
		switched()
		if last != "" {
			if got := next(); got != last {
				t.Errorf("the next Space first got %s, want the other name, %s", got, last)
			}
		}
		if got := next(); got != path {
			t.Errorf("the next Space got %s, want %s", got, path)
		}
		last = path
	}
	b.Close()
	switched()
	select {
	case p := <-set:
		t.Errorf("set %s after closing", p)
	case <-time.After(50 * time.Millisecond):
	}
}

// This only covers the report at the start. A test cannot switch Spaces, and a
// real switch has failed where this passed, so try one by hand after a change.
func TestSpaceWatcherReports(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	heard := false
	err := watchSpaces(ctx, func() { heard = true; cancel() })
	if !heard {
		t.Errorf("the helper never reported: %v", err)
	}
}
