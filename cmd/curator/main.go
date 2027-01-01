// Curator looks after the game of the day: it fills the queue and builds the
// web site and feed from it. Run it from the top of the repository:
//
//	go run ./cmd/curator list
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/apetresc/mainichigo/games"
	"github.com/apetresc/mainichigo/internal/feed"
	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/source"
	"github.com/apetresc/mainichigo/internal/theme"
)

const usage = `Curator looks after the game of the day.

Usage: go run ./cmd/curator <command>

  list                 show the coming days
  add [options] GAME   queue a game: a file, a web address, or - for stdin
  check                look for mistakes in every game
  serve                preview the site, with the whole queue, in a browser
  build [options]      write the site and the feed to a directory

"add -h" and "build -h" list their options.
`

func main() {
	commands := map[string]func([]string) error{"list": list, "add": add, "check": check, "serve": serve, "build": buildCommand}
	if len(os.Args) < 2 || commands[os.Args[1]] == nil {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := commands[os.Args[1]](os.Args[2:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "curator:", err)
		os.Exit(1)
	}
}

const queueDir = "games/queue"

// collection is everything the curator works from.
type collection struct {
	About struct {
		Title, Description, Site, Source, Start string
	}
	Queue   map[string]*games.Game // by day
	Reserve []*games.Game
}

func load() (*collection, error) {
	c := &collection{Queue: map[string]*games.Game{}}
	md, err := toml.DecodeFile("games/feed.toml", &c.About)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("games/feed.toml is not here; run this from the top of the repository")
		}
		return nil, err
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		return nil, fmt.Errorf("games/feed.toml: unknown setting %q", extra[0].String())
	}
	if _, err := time.Parse(feed.DayFormat, c.About.Start); err != nil {
		return nil, fmt.Errorf("games/feed.toml: start should be a date like 2026-12-25")
	}
	if !strings.HasSuffix(c.About.Site, "/") {
		return nil, errors.New("games/feed.toml: site should end in a slash")
	}
	root := os.DirFS(".")
	if c.Reserve, err = games.Load(root, "games/reserve"); err != nil {
		return nil, err
	}
	queued, err := games.Load(root, queueDir)
	if err != nil {
		return nil, err
	}
	for _, g := range queued {
		if _, err := time.Parse(feed.DayFormat, g.Name); err != nil {
			return nil, fmt.Errorf("%s/%s.sgf should be named after its day, like 2026-12-25.sgf", queueDir, g.Name)
		}
		c.Queue[g.Name] = g
	}
	// A card without a game is probably a typo in a date.
	cards, _ := filepath.Glob(queueDir + "/*.toml")
	for _, path := range cards {
		if day := strings.TrimSuffix(filepath.Base(path), ".toml"); c.Queue[day] == nil {
			return nil, fmt.Errorf("%s has no game beside it", path)
		}
	}
	return c, nil
}

// on returns the game for a day, and whether someone picked it.
func (c *collection) on(day time.Time) (g *games.Game, picked bool) {
	if g := c.Queue[day.Format(feed.DayFormat)]; g != nil {
		return g, true
	}
	return games.ForDay(c.Reserve, day), false
}

func today() time.Time {
	y, m, d := time.Now().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func list(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	days := fs.Int("days", 10, "how many days to show")
	past := fs.Int("past", 0, "also show the games picked for this many days before today")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := load()
	if err != nil {
		return err
	}
	end := today().AddDate(0, 0, *days)
	for day := range c.Queue {
		if d, _ := time.Parse(feed.DayFormat, day); !d.Before(end) {
			end = d.AddDate(0, 0, 1)
		}
	}
	for d := today().AddDate(0, 0, -*past); d.Before(end); d = d.AddDate(0, 0, 1) {
		g, picked := c.on(d)
		if !picked && d.Before(today()) {
			continue
		}
		mark := "        "
		if picked {
			mark = "picked  "
		}
		style := g.Card.Style
		if style == "" {
			style = "-"
		}
		fmt.Printf("%s  %s%-8s %4d moves  %s\n", d.Format("Mon 2006-01-02"), mark, style, len(g.Go.Moves), label(g))
	}
	fmt.Println("\nDays without \"picked\" fall back to games/reserve.")
	return nil
}

// label is a game's title, and who played it if the title does not say.
func label(g *games.Game) string {
	title, players := g.Title(), g.Go.Info.Title()
	if title == players {
		return title
	}
	return title + " (" + players + ")"
}

func check([]string) error {
	c, err := load()
	if err != nil {
		return err
	}
	mistakes, doubts := c.review(today())
	for _, d := range doubts {
		fmt.Println("Look again:", d)
	}
	if mistakes != nil {
		return mistakes
	}
	fmt.Printf("%d queued and %d reserve games are fine.\n", len(c.Queue), len(c.Reserve))
	return nil
}

// review looks at the games for the days after a given one. What has already
// been shown is past mending, and must not hold up the next game.
func (c *collection) review(after time.Time) (mistakes error, doubtful []string) {
	for _, day := range slices.Sorted(maps.Keys(c.Queue)) {
		if day <= after.Format(feed.DayFormat) {
			continue
		}
		g := c.Queue[day]
		if err := broken(g.Go); err != nil {
			mistakes = errors.Join(mistakes, fmt.Errorf("%s: %w", day, err))
		}
		if where := c.repeated(g.Go, day); where != "" && !g.Card.Repeat {
			mistakes = errors.Join(mistakes, fmt.Errorf("%s: this game is already %s; pick another, or put repeat = true in %s.toml", day, where, day))
		}
		for _, d := range doubts(g.Go, g.Card) {
			doubtful = append(doubtful, day+": "+d)
		}
	}
	return mistakes, doubtful
}

var ogsPage = regexp.MustCompile(`^https?://(?:www\.)?online-go\.com/(?:#/)?(?:api/v1/games|game(?:/view)?)/(\d+)`)

func add(args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	day := fs.String("day", "", "the day it is for, like 2026-12-25 (default: the next free one, from tomorrow)")
	replace := fs.Bool("replace", false, "take the place of a game already queued for that day")
	repeat := fs.Bool("repeat", false, "allow a game that is already in the queue or in reserve")
	raw := fs.Bool("raw", false, "keep the file as it is, with its comments and variations")
	var card games.Card
	fs.StringVar(&card.Title, "title", "", "title (default: the players)")
	fs.StringVar(&card.Note, "note", "", "a few words about the game; a blank line starts a new paragraph")
	fs.StringVar(&card.Style, "style", "", "suggested style")
	fs.StringVar(&card.Curve, "curve", "", "suggested curve")
	fs.StringVar(&card.Light, "light", "", "suggested light")
	fs.Func("set", "suggested style setting, STYLE.NAME=VALUE; can be repeated", func(s string) error {
		k, v, ok := strings.Cut(s, "=")
		style, name, dotted := strings.Cut(k, ".")
		if !ok || !dotted {
			return errors.New("want STYLE.NAME=VALUE")
		}
		if card.Styles == nil {
			card.Styles = map[string]map[string]any{}
		}
		if card.Styles[style] == nil {
			card.Styles[style] = map[string]any{}
		}
		card.Styles[style][name] = v
		return nil
	})
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), "Usage: curator add [options] GAME\n\nGAME is a file, a web address (pages on online-go.com work too), or - for stdin.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("name one game, after the options")
	}
	c, err := load()
	if err != nil {
		return err
	}

	data, err := read(fs.Arg(0))
	if err != nil {
		return err
	}
	g, err := goban.Load(string(data))
	if err != nil {
		return err
	}
	if err := broken(g); err != nil {
		return err
	}
	if err := card.Check(); err != nil {
		return err
	}
	// Write numbers as numbers, not as the text they were typed as.
	for style, params := range card.Styles {
		look, _ := theme.Resolve(theme.Theme{Style: style, Styles: card.Styles})
		for k := range params {
			params[k] = look.Values[k]
		}
	}

	if *day == "" {
		d := today().AddDate(0, 0, 1)
		for c.Queue[d.Format(feed.DayFormat)] != nil {
			d = d.AddDate(0, 0, 1)
		}
		*day = d.Format(feed.DayFormat)
	}
	d, err := time.Parse(feed.DayFormat, *day)
	if err != nil {
		return fmt.Errorf("-day %q should look like 2026-12-25", *day)
	}
	if old := c.Queue[*day]; old != nil && !*replace {
		return fmt.Errorf("%s already has %q; use -replace to change it", *day, old.Title())
	}
	if where := c.repeated(g, *day); where != "" {
		if !*repeat {
			return fmt.Errorf("this game is already %s; pick another, or use -repeat", where)
		}
		card.Repeat = true
	}
	if *raw {
		if !strings.HasSuffix(string(data), "\n") {
			data = append(data, '\n')
		}
	} else {
		data = []byte(g.SGF())
	}
	base := filepath.Join(queueDir, *day)
	if err := source.WriteFile(base+".sgf", data); err != nil {
		return err
	}
	if err := os.Remove(base + ".toml"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if text, err := cardText(card); err != nil {
		return err
	} else if text != "" {
		if err := source.WriteFile(base+".toml", []byte(text)); err != nil {
			return err
		}
	}
	title := card.Title
	if title == "" {
		title = g.Info.Title()
	}
	fmt.Printf("%s: %s, %d moves\n%s.sgf\n%s\n", d.Format("Monday 2 January 2006"), title, len(g.Moves), base, deadline(d, time.Now()))
	fmt.Printf("\nThe record says:\n%s", facts(g))
	for _, d := range doubts(g, card) {
		fmt.Println("Look again:", d)
	}
	return nil
}

// repeated says where else a game is, or "" if this is its first time. A day's
// own game does not count.
func (c *collection) repeated(g *goban.Game, day string) string {
	for _, d := range slices.Sorted(maps.Keys(c.Queue)) {
		if d != day && sameGame(g, c.Queue[d].Go) {
			return "queued for " + d
		}
	}
	for _, r := range c.Reserve {
		if sameGame(g, r.Go) {
			return "in reserve, as " + r.Name
		}
	}
	return ""
}

// sameGame compares moves, since records of one game rarely agree on names.
// They may not agree on where it stopped either, but no two games go the same
// way for this long.
func sameGame(a, b *goban.Game) bool {
	const enough = 60
	if a.Size != b.Size || len(a.Moves) != len(b.Moves) && min(len(a.Moves), len(b.Moves)) < enough {
		return false
	}
	for i := range min(len(a.Moves), len(b.Moves), enough) {
		p, q := a.Moves[i], b.Moves[i]
		if p.Color != q.Color || p.Pass != q.Pass || p.X != q.X || p.Y != q.Y {
			return false
		}
	}
	return true
}

// facts lists what a record says about its game, to be checked elsewhere.
func facts(g *goban.Game) string {
	i := g.Info
	var b strings.Builder
	for _, f := range [][2]string{
		{"Black", strings.TrimSpace(i.Black + " " + i.BlackRank)}, {"White", strings.TrimSpace(i.White + " " + i.WhiteRank)},
		{"Event", strings.TrimSpace(i.Event + " " + i.Round)}, {"Date", i.Date}, {"Result", i.Outcome()},
	} {
		if f[1] == "" {
			f[1] = "(missing)"
		}
		fmt.Fprintf(&b, "  %-7s %s\n", f[0], f[1])
	}
	return b.String()
}

// broken finds a move that cannot have been played, as in a garbled record.
func broken(g *goban.Game) error {
	for n, m := range g.Moves {
		if !m.Pass && g.At(n).At(m.X, m.Y) != goban.Empty {
			return fmt.Errorf("move %d is on top of another stone, so the record is wrong", n+1)
		}
	}
	return nil
}

// doubts are signs that something is missing. There can be a good reason, so
// they are for whoever queues the game to judge.
func doubts(g *goban.Game, card games.Card) []string {
	var out []string
	if g.Info.Outcome() == "" {
		out = append(out, "there is no result, so the game may not be over.")
	}
	if card.Title == "" || strings.TrimSpace(card.Note) == "" {
		out = append(out, "it has no title or no note.")
	}
	return out
}

// deadline says how soon the game for a day has to be published.
func deadline(day, now time.Time) string {
	begins := day.Add(-headStart)
	switch {
	case now.Before(begins):
		return "Publish it by " + begins.Format("15:04 UTC on Monday 2 January") + ", when that day begins in the first time zone."
	case now.Before(day):
		return "That day has begun in some time zones. People there will switch to this game within about an hour of it being published."
	default:
		return "That day has begun, so people who already have a game for it will keep that one."
	}
}

// cardText lays a card out the way a person would, note and all.
func cardText(c games.Card) (string, error) {
	var b strings.Builder
	if c.Title != "" {
		if err := toml.NewEncoder(&b).Encode(struct {
			Title string `toml:"title"`
		}{c.Title}); err != nil {
			return "", err
		}
	}
	if note := strings.TrimSpace(c.Note); note != "" {
		note = strings.NewReplacer(`\`, `\\`, `"""`, `\"\"\"`).Replace(note)
		b.WriteString("note = \"\"\"\n" + note + "\n\"\"\"\n")
	}
	if c.Repeat {
		b.WriteString("repeat = true\n")
	}
	enc := toml.NewEncoder(&b)
	enc.Indent = ""
	if err := enc.Encode(c.Theme); err != nil {
		return "", err
	}
	return b.String(), nil
}

func read(from string) ([]byte, error) {
	if from == "-" {
		return io.ReadAll(os.Stdin)
	}
	if m := ogsPage.FindStringSubmatch(from); m != nil {
		from = "https://online-go.com/api/v1/games/" + m[1] + "/sgf"
	}
	if strings.HasPrefix(from, "http://") || strings.HasPrefix(from, "https://") {
		return source.Download(context.Background(), from)
	}
	return os.ReadFile(from)
}

func buildCommand(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	out := fs.String("o", "public", "directory to write to")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := load()
	if err != nil {
		return err
	}
	return c.build(*out, time.Now(), 0)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "localhost:8080", "address to listen on")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := load()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "mainichigo-site-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	c.About.Site = "http://" + *addr + "/"
	ahead := 0
	for day := range c.Queue {
		d, _ := time.Parse(feed.DayFormat, day)
		ahead = max(ahead, int(d.Sub(today()).Hours()/24))
	}
	if err := c.build(dir, time.Now(), ahead); err != nil {
		return err
	}
	fmt.Printf("%s shows the site as it is now. Restart to see changes to the queue.\n", c.About.Site)
	if ahead > 0 {
		fmt.Printf("Add a day to look ahead, for example %s#%s\n", c.About.Site, today().AddDate(0, 0, ahead).Format(feed.DayFormat))
	}
	files := http.FileServer(http.Dir(dir))
	server := &http.Server{Addr: *addr, ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Pick up edits to the page itself without a restart.
		if name := filepath.Base(r.URL.Path); r.URL.Path == "/"+name {
			if data, err := os.ReadFile(filepath.Join("site", name)); err == nil {
				w.Header().Set("Cache-Control", "no-store")
				http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
				return
			}
		}
		files.ServeHTTP(w, r)
	})}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	go func() { <-ctx.Done(); server.Close() }()
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
