package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apetresc/mainichigo/games"
	"github.com/apetresc/mainichigo/internal/feed"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/sky"
	"github.com/apetresc/mainichigo/internal/theme"
)

const (
	// The site is rebuilt once a day and has to hold every reader's game until
	// the next time. The first place on Earth to reach a new day is 14 hours
	// ahead of UTC, and scheduled builds can run hours late.
	horizon = 48 * time.Hour

	// recentDays is how long unpicked days stay listed, and how far back the
	// feed goes.
	recentDays = 14

	// headStart is how long before midnight UTC a day begins where it begins
	// first. A game published by then reaches everyone in time.
	headStart = 14 * time.Hour

	// unfinished is a style that the web site does not show for now. The
	// program still has it, and the feed still suggests it. Empty for none.
	unfinished = "relief"
)

// day is what the web page needs to know about one day.
type day struct {
	Day     string      `json:"day"`
	Title   string      `json:"title"`
	Note    string      `json:"note,omitempty"`
	Players string      `json:"players"`
	Event   string      `json:"event,omitempty"`
	Played  string      `json:"played,omitempty"`
	Result  string      `json:"result,omitempty"`
	Moves   int         `json:"moves"`
	Picked  bool        `json:"picked"`
	Theme   theme.Theme `json:"theme"` // for the site; the feed has the card's own

	game *games.Game
}

// siteTheme is a game's look as the web site shows it: its own, or the default
// style if its own is unfinished.
func siteTheme(t theme.Theme) theme.Theme {
	if unfinished != "" && t.Style == unfinished {
		t.Style, t.Styles = "", nil
	}
	return t
}

// days lists the days to publish, newest first.
func (c *collection) days(now time.Time, ahead int) []day {
	start, _ := time.Parse(feed.DayFormat, c.About.Start)
	now = now.UTC()
	last := now.Add(horizon)
	if d := now.AddDate(0, 0, ahead); d.After(last) {
		last = d
	}
	recent := now.AddDate(0, 0, -recentDays)
	var out []day
	for d := time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, time.UTC); !d.Before(start); d = d.AddDate(0, 0, -1) {
		g, picked := c.on(d)
		if g == nil || (!picked && d.Before(recent)) {
			continue
		}
		i := g.Go.Info
		out = append(out, day{
			Day: d.Format(feed.DayFormat), Title: g.Title(), Note: g.Card.Note, Players: i.Title(),
			Event: i.Event, Played: i.Date, Result: i.Outcome(), Moves: len(g.Go.Moves),
			Picked: picked, Theme: siteTheme(g.Card.Theme), game: g,
		})
	}
	return out
}

func (c *collection) build(dir string, now time.Time, ahead int) error {
	list := c.days(now, ahead)
	if len(list) == 0 {
		return errors.New("there is nothing to publish: start is in the future")
	}
	if err := os.MkdirAll(filepath.Join(dir, "days"), 0o755); err != nil {
		return err
	}

	// The slow parts have nothing to do with each other.
	var wg sync.WaitGroup
	errs := make([]error, len(list)+2)
	limit := make(chan struct{}, 4)
	for i, d := range list {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			errs[i] = errors.Join(
				os.WriteFile(filepath.Join(dir, "days", d.Day+".sgf"), []byte(d.game.SGF), 0o644),
				picture(filepath.Join(dir, "days", d.Day+".jpg"), d, 960, 600))
		})
	}
	wg.Go(func() { errs[len(list)] = buildWasm(dir) })
	wg.Go(func() { errs[len(list)+1] = picture(filepath.Join(dir, "card.jpg"), current(list, now), 1200, 630) })
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}

	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "days.json"), data, 0o644); err != nil {
		return err
	}
	if err := c.writeFeed(filepath.Join(dir, "feed.xml"), list, now); err != nil {
		return err
	}
	return c.writePages(dir, list, now)
}

// current is the game for the middle of the world's clock, for the parts of
// the site that cannot ask the reader what day it is.
func current(list []day, now time.Time) day {
	want := now.UTC().Format(feed.DayFormat)
	for _, d := range list {
		if d.Day <= want {
			return d
		}
	}
	return list[len(list)-1]
}

// picture draws a day's game partway through, in the look the site gives it.
func picture(path string, d day, w, h int) error {
	look, errs := theme.Resolve(d.Theme)
	if errs != nil {
		return errors.Join(errs...)
	}
	date, _ := time.Parse(feed.DayFormat, d.Day)
	noonish := date.Add(15 * time.Hour)
	f := render.Frame{
		Pos: d.game.Go.At(d.Moves * 6 / 10), Style: look.Style, Values: look.Values,
		Light: look.LightAt(noonish, sky.Place{Lat: 40}),
	}
	s := f.Scene(w, h)
	img := look.Style.New(s, look.Values).Image(s)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 84}); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

func buildWasm(dir string) error {
	out, err := filepath.Abs(filepath.Join(dir, "mainichigo.wasm"))
	if err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", out, "./cmd/wasm")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if text, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building the web renderer: %w\n%s", err, text)
	}
	// This has to come from the same version of Go as the compiler.
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	glue, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "wasm_exec.js"), glue, 0o644)
}

func (c *collection) writeFeed(path string, list []day, now time.Time) error {
	site := c.About.Site
	var entries []feed.Entry
	oldest := now.AddDate(0, 0, -recentDays).Format(feed.DayFormat)
	today := now.UTC().Format(feed.DayFormat)
	for _, d := range list {
		// Whatever the feed says about a day is final for those who have read
		// it. Until the day itself, leave out games that nobody picked: the
		// desktop shows the same ones meanwhile, but keeps asking.
		if !d.Picked && d.Day > today {
			continue
		}
		if d.Day < oldest {
			break
		}
		entries = append(entries, feed.Entry{
			Day: d.Day, Title: d.Title, Note: d.Note, Link: site + "#" + d.Day,
			SGF: d.game.SGF, URL: site + "days/" + d.Day + ".sgf", Theme: d.game.Card.Theme,
		})
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	ch := feed.Channel{Title: c.About.Title, Description: c.About.Description, Site: site, Self: site + "feed.xml", Built: now}
	err = feed.Write(f, ch, entries, func(e feed.Entry) time.Time {
		// When the day begins, where it begins first. Coming days are in the
		// feed early, but readers distrust dates in the future.
		d, _ := time.Parse(feed.DayFormat, e.Day)
		if t := d.Add(-headStart); t.Before(now) {
			return t
		}
		return now
	}, func(e feed.Entry) string { return site + "days/" + e.Day + ".jpg" })
	return errors.Join(err, f.Close())
}

// writePages copies site/ and fills in the templates.
func (c *collection) writePages(dir string, list []day, now time.Time) error {
	files, err := os.ReadDir("site")
	if err != nil {
		return err
	}
	// Browsers may hold on to old scripts for a while. A name that changes
	// with the contents makes sure the pieces of a page belong together.
	sum := sha256.New()
	names := []string{filepath.Join(dir, "mainichigo.wasm"), filepath.Join(dir, "wasm_exec.js")}
	for _, f := range files {
		names = append(names, filepath.Join("site", f.Name()))
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		sum.Write(data)
	}
	page := map[string]any{
		"About": c.About, "Today": current(list, now), "Build": fmt.Sprintf("%x", sum.Sum(nil)[:6]),
		"Unfinished": unfinished,
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join("site", f.Name()))
		if err != nil {
			return err
		}
		if filepath.Ext(f.Name()) == ".html" {
			t, err := template.New(f.Name()).Parse(string(data))
			if err != nil {
				return err
			}
			var b bytes.Buffer
			if err := t.Execute(&b, page); err != nil {
				return err
			}
			data = b.Bytes()
		}
		if err := os.WriteFile(filepath.Join(dir, f.Name()), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
