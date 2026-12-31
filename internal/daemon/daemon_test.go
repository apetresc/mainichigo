package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/config"
	"github.com/apetresc/mainichigo/internal/desktop"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/sky"
	"github.com/apetresc/mainichigo/internal/theme"
)

// fakeDesktop records what it is asked to show.
type fakeDesktop struct {
	frames []render.Frame
	times  []time.Time
	fades  []time.Duration
	now    func() time.Time
}

func (f *fakeDesktop) Show(_ context.Context, fr render.Frame, fade time.Duration) error {
	f.frames, f.fades = append(f.frames, fr), append(f.fades, fade)
	f.times = append(f.times, f.now())
	return nil
}
func (f *fakeDesktop) Gone() <-chan struct{} { return nil }
func (f *fakeDesktop) Close() error          { return nil }

// simulate runs a daemon against a clock that jumps from one deadline to the
// next, so that days pass in milliseconds.
func simulate(t *testing.T, cfg config.Config, from, to time.Time) *fakeDesktop {
	t.Helper()
	now := from
	clock := func() time.Time { return now }
	screen := &fakeDesktop{now: clock}
	ctx, stop := context.WithCancel(t.Context())
	d := &Daemon{
		CacheDir: t.TempDir(), Log: func(string, ...any) {},
		Load: func() (config.Config, error) { return cfg, nil },
		Open: func(string, desktop.Options) (string, desktop.Backend, error) { return "fake", screen, nil },
		Now:  clock,
	}
	d.After = func(wait time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		if d.stale(now) { // a fetch is running: let it finish
			return time.After(time.Millisecond)
		}
		now = now.Add(max(wait, time.Second))
		if now.After(to) {
			stop()
			return nil
		}
		c <- now
		return c
	}
	if err := d.Run(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return screen
}

func testConfig(t *testing.T, sgf string) config.Config {
	path := filepath.Join(t.TempDir(), "g.sgf")
	if err := os.WriteFile(path, []byte(sgf), 0o644); err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Sources = []config.Source{{Type: "file", Path: path}}
	return c
}

func TestADay(t *testing.T) {
	c := testConfig(t, "(;SZ[9];B[aa];W[bb];B[cc])")
	c.Theme = theme.Theme{Style: "classic", Curve: "linear 08:00-16:00"}
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	got := simulate(t, c, day, day.Add(24*time.Hour-time.Second))
	want := []time.Duration{0, 10 * time.Hour, 12 * time.Hour, 14 * time.Hour}
	if len(got.frames) != len(want) {
		t.Fatalf("drew %d frames, want %d: one per position", len(got.frames), len(want))
	}
	for i, at := range want {
		if got.frames[i].Pos.Number != i || got.times[i].Sub(day)-at > time.Second {
			t.Errorf("position %d appeared at %v, want %v", got.frames[i].Pos.Number, got.times[i].Sub(day), at)
		}
		if got.fades[i] == 0 {
			t.Errorf("move %d did not fade in", i)
		}
	}
}

// While the feed has nothing for today, the daemon shows a stand-in and keeps
// asking, at least once an hour. When a game turns up it takes over, for good.
func TestLatePickReplacesTheStandIn(t *testing.T) {
	const tooEarly = 7
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		item := func(day, sgf string) string {
			return "<item><title>" + day + "</title><go:day>" + day + "</go:day><go:sgf>" + sgf + "</go:sgf></item>"
		}
		items := item("2026-12-24", "(;SZ[13];B[aa])")
		if asked.Add(1) > tooEarly {
			items += item("2026-12-25", "(;SZ[9];B[aa];W[bb])")
		}
		fmt.Fprint(w, `<rss version="2.0" xmlns:go="https://apetresc.github.io/mainichigo/ns/1"><channel>`+items+`</channel></rss>`)
	}))
	defer srv.Close()
	c := config.Default()
	c.Sources = []config.Source{{Type: "feed", URL: srv.URL}}
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	got := simulate(t, c, day, day.Add(20*time.Hour))

	if size := got.frames[0].Pos.Size; size != 19 {
		t.Errorf("the stand-in is played on a board of %d", size)
	}
	var switched time.Duration
	for i, f := range got.frames {
		switch {
		case f.Pos.Size == 9 && switched == 0:
			switched = got.times[i].Sub(day)
		case f.Pos.Size != 9 && switched != 0:
			t.Fatal("the stand-in came back")
		}
	}
	if switched == 0 || switched > tooEarly*time.Hour {
		t.Errorf("the pick took over after %v", switched)
	}
	if n := asked.Load(); n != tooEarly+1 {
		t.Errorf("the feed was read %d times, want %d", n, tooEarly+1)
	}
	t.Logf("switched after %v", switched)
}

func TestMidnightStartsAgain(t *testing.T) {
	c := testConfig(t, "(;SZ[9];B[aa];W[bb];B[cc])")
	c.Theme = theme.Theme{Style: "classic"}
	day := time.Date(2026, 12, 25, 22, 0, 0, 0, time.UTC)
	got := simulate(t, c, day, day.Add(5*time.Hour))
	if n := len(got.frames); n < 2 || got.frames[0].Pos.Number != 3 || got.frames[1].Pos.Number != 0 {
		t.Fatalf("want the finished game, then an empty board; got %d frames", n)
	}
	if at := got.times[1]; at.Day() != 26 || at.Hour() != 0 || at.Minute() > 1 {
		t.Errorf("the new game started at %v", at)
	}
}

func TestLightFollowsTheSunOnlyWhenItMatters(t *testing.T) {
	c := testConfig(t, "(;SZ[9];B[aa])")
	c.Location = []float64{43.65, -79.38}
	c.Theme = theme.Theme{Style: "kaya", Curve: "linear 00:00-00:01"}
	day := time.Date(2026, 6, 21, 0, 5, 0, 0, time.FixedZone("EDT", -4*3600))
	got := simulate(t, c, day, day.Add(23*time.Hour))
	if n := len(got.frames); n < 30 || n > 200 {
		t.Errorf("%d redraws for the sun in a day", n)
	}
	for i, at := range got.times[1:] {
		if at.Hour() < 3 {
			t.Errorf("redraw %d at %v, in the dark", i, at)
		}
		if got.fades[i+1] != 0 {
			t.Errorf("redraw %d fades through a change nobody can see", i)
		}
	}
	c.Theme.Light = "17:30"
	if got := simulate(t, c, day, day.Add(23*time.Hour)); len(got.frames) != 1 {
		t.Errorf("a fixed light was redrawn %d times", len(got.frames))
	}
}

func TestControlSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "mg") // socket paths must be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if _, err := Send(dir, "status"); err != ErrNotRunning {
		t.Errorf("got %v", err)
	}
	requests, stop, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	go func() {
		for r := range requests {
			r.reply(Status{Title: r.Name})
		}
	}()
	if s, err := Send(dir, "reload"); err != nil || s.Title != "reload" {
		t.Errorf("got %+v %v", s, err)
	}
	if _, _, err := Listen(dir); err == nil {
		t.Error("a second copy should refuse to start")
	}
}

func TestChangingTheLightTakesEffect(t *testing.T) {
	c := testConfig(t, "(;SZ[9];B[aa])")
	c.Theme = theme.Theme{Style: "kaya", Curve: "linear 00:00-00:01", Light: "12:00"}
	screen := &fakeDesktop{now: time.Now}
	d := &Daemon{
		CacheDir: t.TempDir(), Log: t.Logf,
		Load: func() (config.Config, error) { return c, nil },
		Open: func(string, desktop.Options) (string, desktop.Backend, error) { return "fake", screen, nil },
	}
	requests := make(chan Request)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- d.Run(ctx, requests) }()
	ask := func(name string) (s Status) {
		got := make(chan Status, 1)
		requests <- Request{name, func(s Status) { got <- s }}
		return <-got
	}
	for ask("status").Total == 0 {
		time.Sleep(time.Millisecond)
	}
	ask("status") // by now the first frame is up
	c.Theme.Light = "off"
	ask("reload")
	ask("status")
	stop()
	<-done
	if n := len(screen.frames); n != 2 || screen.frames[1].Light != sky.Studio {
		t.Errorf("after switching the light off there were %d frames", n)
	}
}

func TestAllSpacesTakesEffectOnReload(t *testing.T) {
	c := testConfig(t, "(;SZ[9];B[aa])")
	var opened []bool
	d := &Daemon{
		CacheDir: t.TempDir(), Log: t.Logf,
		Load: func() (config.Config, error) { return c, nil },
		Open: func(_ string, o desktop.Options) (string, desktop.Backend, error) {
			opened = append(opened, o.AllSpaces)
			return "fake", &fakeDesktop{now: time.Now}, nil
		},
	}
	d.reload()
	if err := d.open(); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, true, false} {
		c.Output.AllSpaces = on
		if err := d.reconfigure(); err != nil {
			t.Fatal(err)
		}
	}
	if want := []bool{false, true, false}; !slices.Equal(opened, want) {
		t.Errorf("the desktop was opened with %v, want %v", opened, want)
	}
}
