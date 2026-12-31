// Package daemon keeps the wallpaper in step with the clock.
package daemon

import (
	"context"
	"fmt"
	"maps"
	"os"
	"reflect"
	"time"

	"github.com/apetresc/mainichigo/internal/config"
	"github.com/apetresc/mainichigo/internal/desktop"
	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/source"
	"github.com/apetresc/mainichigo/internal/theme"
)

// Daemon shows the game of the day, move by move.
type Daemon struct {
	CacheDir string
	Log      func(format string, args ...any)

	// These can be replaced in tests.
	Load  func() (config.Config, error)
	Open  func(name string, o desktop.Options) (string, desktop.Backend, error)
	Now   func() time.Time
	After func(time.Duration) <-chan time.Time

	cfg     config.Config
	cfgErr  error
	backend desktop.Backend
	method  string
	today   *source.Today
	look    theme.Look
	retry   int
	retryAt time.Time

	shown *render.Frame
	force bool // the look has changed, so do not hold the light
	next  time.Time
	seen  time.Time      // when the light was last compared with what is shown
	view  *render.Canvas // for output.save
}

// Status is what "mainichigo status" reports.
type Status struct {
	Title, Note, Players, Event, Date, Result string

	From     string
	Day      string
	Move     int
	Total    int
	Next     time.Time
	Style    string
	Curve    string
	Method   string
	Config   string // a complaint about the config file
	PID      int
	StandIn  bool // a better source may still answer
	Finished bool
}

// maxSleep bounds how stale the picture can be after the computer wakes up or
// the clock changes, since timers do not run while it is asleep.
const maxSleep = time.Minute

// Run shows games until the context ends or the desktop goes away.
func (d *Daemon) Run(ctx context.Context, requests <-chan Request) error {
	if d.Load == nil {
		d.Load = config.Load
	}
	if d.Open == nil {
		d.Open = desktop.Open
	}
	if d.Now == nil {
		d.Now = localClock()
	}
	if d.After == nil {
		d.After = time.After
	}
	d.reload()
	if err := d.open(); err != nil {
		return err
	}
	defer func() { d.backend.Close() }()

	fetched := make(chan *source.Today, 1)
	fetching := false
	stamp := configStamp()
	for {
		now := d.Now()
		if !fetching && d.stale(now) {
			fetching = true
			daily := &source.Daily{Sources: d.cfg.Sources, CacheDir: d.CacheDir, Log: d.Log}
			go func() { fetched <- daily.Get(ctx, now) }()
		}
		if d.today != nil {
			if err := d.show(ctx, now); err != nil {
				select {
				case <-d.backend.Gone():
					return err
				default:
					d.Log("cannot change the wallpaper: %v", err)
				}
			}
		}

		wait := maxSleep
		if !d.next.IsZero() {
			wait = min(wait, max(0, d.next.Sub(now)))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-d.backend.Gone():
			return fmt.Errorf("the desktop went away")
		case t := <-fetched:
			fetching = false
			d.adopt(t, now)
		case r := <-requests:
			switch r.Name {
			case "reload":
				stamp = configStamp()
				if err := d.reconfigure(); err != nil {
					return err
				}
				d.retryAt = time.Time{}
				if d.today != nil && d.today.Provisional {
					d.retryAt = now
				}
				r.reply(d.status())
			case "quit":
				r.reply(d.status())
				return nil
			default:
				r.reply(d.status())
			}
		case <-d.After(wait):
			if s := configStamp(); s != stamp {
				stamp = s
				if err := d.reconfigure(); err != nil {
					return err
				}
			}
		}
	}
}

// reload reads the config file. If it has a mistake, the settings already in
// use stay in force.
func (d *Daemon) reload() {
	cfg, err := d.Load()
	d.cfgErr = err
	if err != nil {
		d.Log("%v", err)
		if d.cfg.Sources != nil {
			return
		}
	}
	d.cfg = cfg
	d.relook()
}

func (d *Daemon) relook() {
	var layers []theme.Theme
	if d.today != nil && d.cfg.ThemeOfTheDay {
		layers = append(layers, d.today.Theme)
	}
	look, errs := theme.Resolve(append(layers, d.cfg.Theme)...)
	for _, err := range errs {
		d.Log("ignoring a setting: %v", err)
	}
	d.look, d.force = look, true
}

func (d *Daemon) open() error {
	method, b, err := d.Open(d.cfg.Output.Method, desktop.Options{
		CacheDir: d.CacheDir, Command: d.cfg.Output.Command, AllSpaces: d.cfg.Output.AllSpaces, Log: d.Log,
	})
	if err != nil {
		return err
	}
	d.method, d.backend, d.shown = method, b, nil
	return nil
}

func (d *Daemon) reconfigure() error {
	old := d.cfg
	d.reload()
	if !reflect.DeepEqual(old.Sources, d.cfg.Sources) {
		d.today = nil // ask again
		d.retry, d.retryAt = 0, time.Time{}
	}
	if a, b := old.Output, d.cfg.Output; a.Method != b.Method || a.Command != b.Command || a.AllSpaces != b.AllSpaces {
		d.backend.Close()
		return d.open()
	}
	return nil
}

func (d *Daemon) stale(now time.Time) bool {
	if d.today == nil || d.today.Day != now.Format("2006-01-02") {
		return true
	}
	return d.today.Provisional && !d.retryAt.IsZero() && !now.Before(d.retryAt)
}

func (d *Daemon) adopt(t *source.Today, now time.Time) {
	fresh := d.today == nil || d.today.Day != t.Day || d.today.SGF != t.SGF
	d.today = t
	if t.Provisional {
		// The network is often a few seconds behind at login. After that,
		// ease off to once an hour.
		wait := []time.Duration{20 * time.Second, time.Minute, 5 * time.Minute, 20 * time.Minute}
		d.retryAt = now.Add(time.Hour)
		if d.retry < len(wait) {
			d.retryAt = now.Add(wait[d.retry])
		}
		d.retry++
	} else {
		d.retry, d.retryAt = 0, time.Time{}
	}
	if fresh {
		d.Log("%s: %s, %d moves, from %s", t.Day, t.Title, len(t.Game.Moves), t.From)
	}
	d.relook()
}

func (d *Daemon) show(ctx context.Context, now time.Time) error {
	total := len(d.today.Game.Moves)
	move := total
	if d.today.Day == now.Format("2006-01-02") {
		move = d.look.Curve.Move(now, total)
		if next, ok := d.look.Curve.Next(now, total); ok {
			d.next = next
		} else {
			d.next = midnight(now)
		}
	} else {
		d.next = now.Add(maxSleep) // yesterday's game rests until today's arrives
	}
	if d.today.Provisional && !d.retryAt.IsZero() && d.retryAt.Before(d.next) {
		d.next = d.retryAt
	}

	f := render.Frame{
		Pos: d.today.Game.At(move), Light: d.look.LightAt(now, d.cfg.Place(now)),
		Style: d.look.Style, Values: d.look.Values,
	}
	if old := d.shown; old != nil && !d.force && old.Style == f.Style && maps.Equal(old.Values, f.Values) {
		// Hold the light still until it would look different, so that a move
		// repaints only its own corner and nothing at all happens between.
		if !d.look.Moves() || old.Light.Near(f.Light) {
			f.Light = old.Light
			if samePosition(old.Pos, f.Pos) {
				d.seen = now
				return nil
			}
		}
	}
	fade := time.Duration(d.cfg.Output.Fade * float64(time.Second))
	if old := d.shown; old != nil && !d.force && samePosition(old.Pos, f.Pos) && now.Sub(d.seen) < 2*maxSleep {
		// The sun has moved by the smallest step worth drawing. Nobody would
		// see that fade, and fading a whole screen is the costliest thing we
		// do. After a night asleep the light does jump, and then it fades.
		fade = 0
	}
	d.seen = now
	if err := d.backend.Show(ctx, f, fade); err != nil {
		return err
	}
	d.shown, d.force = &f, false
	return d.save(f)
}

func samePosition(a, b *goban.Position) bool {
	return a.Size == b.Size && a.Number == b.Number && len(render.Changed(a, b)) == 0
}

// save keeps output.save up to date.
func (d *Daemon) save(f render.Frame) error {
	if d.cfg.Output.Save == "" {
		d.view = nil
		return nil
	}
	w, h, err := desktop.ScreenSize()
	if err != nil {
		w, h = 1920, 1080
	}
	if d.view == nil || d.view.W != w || d.view.H != h {
		d.view = render.NewCanvas(w, h, render.RGBA)
	}
	d.view.Update(f)
	return desktop.SavePNG(config.Expand(d.cfg.Output.Save), d.view)
}

func (d *Daemon) status() Status {
	s := Status{Method: d.method, PID: os.Getpid(), Next: d.next, Style: d.look.Style.Name, Curve: d.look.Curve.String()}
	if d.cfgErr != nil {
		s.Config = d.cfgErr.Error()
	}
	if t := d.today; t != nil {
		i := t.Game.Info
		s.Title, s.Note, s.From, s.Day, s.StandIn = t.Title, t.Note, t.From, t.Day, t.Provisional
		s.Players, s.Event, s.Date, s.Result = i.Title(), i.Event, i.Date, i.Outcome()
		s.Total = len(t.Game.Moves)
		if d.shown != nil {
			s.Move = d.shown.Pos.Number
		}
		s.Finished = s.Move == s.Total
	}
	return s
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
}

// configStamp changes whenever the config file does.
func configStamp() string {
	path, err := config.Path()
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	return fmt.Sprint(info.ModTime().UnixNano(), info.Size())
}
