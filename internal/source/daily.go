package source

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/apetresc/mainichigo/internal/config"
	"github.com/apetresc/mainichigo/internal/feed"
	"github.com/apetresc/mainichigo/internal/goban"
)

// Today is the game being shown.
type Today struct {
	Pick
	Day string

	// Provisional means a source higher up the list failed, so it is worth
	// asking again later: the laptop has just woken up, or the feed is late.
	Provisional bool

	Game *goban.Game `json:"-"`

	// Key identifies the source list, so that editing it takes effect at once.
	Key string
}

// Daily picks a game per day from a list of sources and remembers it.
type Daily struct {
	Sources  []config.Source
	CacheDir string
	Log      func(format string, args ...any)
}

// Get returns the game for a day. It never fails: the built-in collection is
// always there to fall back on.
func (d *Daily) Get(ctx context.Context, day time.Time) *Today {
	key, _ := json.Marshal(d.Sources)
	want := day.Format(feed.DayFormat)
	cached := d.load()
	if cached != nil && (cached.Day != want || cached.Key != string(key)) {
		cached = nil
	}
	if cached != nil && !cached.Provisional {
		return cached
	}

	failed := false
	for _, c := range d.Sources {
		t, err := d.try(ctx, c, day)
		if err != nil {
			d.Log("no game from %s: %v", describe(c), err)
			failed = true
			continue
		}
		t.Day, t.Key, t.Provisional = want, string(key), failed
		d.save(t)
		return t
	}
	if cached != nil {
		return cached
	}
	t, err := d.try(ctx, config.Source{Type: "builtin"}, day)
	if err != nil {
		panic(err) // the collection is checked by the tests
	}
	t.Day, t.Key, t.Provisional = want, string(key), true
	d.save(t)
	return t
}

func (d *Daily) try(ctx context.Context, c config.Source, day time.Time) (*Today, error) {
	s, err := New(c, d.CacheDir)
	if err != nil {
		return nil, err
	}
	p, err := s.Fetch(ctx, day)
	if err != nil {
		return nil, err
	}
	g, err := goban.Load(p.SGF)
	if err != nil {
		return nil, err
	}
	if p.Title == "" {
		p.Title = g.Info.Title()
	}
	return &Today{Pick: p, Game: g}, nil
}

func describe(c config.Source) string {
	for _, v := range []string{c.URL, c.Path, c.Player, c.Command} {
		if v != "" {
			return fmt.Sprintf("%s (%s)", c.Type, v)
		}
	}
	return c.Type
}

func (d *Daily) path() string { return filepath.Join(d.CacheDir, "today.json") }

func (d *Daily) load() *Today {
	data, err := os.ReadFile(d.path())
	if err != nil {
		return nil
	}
	t := &Today{}
	if json.Unmarshal(data, t) != nil {
		return nil
	}
	if t.Game, err = goban.Load(t.SGF); err != nil {
		return nil
	}
	return t
}

func (d *Daily) save(t *Today) {
	data, err := json.MarshalIndent(t, "", "  ")
	if err == nil {
		err = WriteFile(d.path(), data)
	}
	if err != nil {
		d.Log("cannot remember today's game: %v", err)
	}
}

// WriteFile replaces a file in one step, so that readers never see half of it.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".mainichigo-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails harmlessly after the rename
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(0o644)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
