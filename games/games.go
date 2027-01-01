// Package games is the collection that ships inside the program, and the
// on-disk format of the curated queue.
//
// A game is a pair of files: NAME.sgf, and an optional NAME.toml with a title,
// a note and a suggested look. In queue/, NAME is the day it is for. The games
// in reserve/ fill the days nobody has picked a game for; because the choice
// depends only on the date, the feed and an offline copy of the program agree
// on it.
package games

import (
	"embed"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/theme"
)

//go:embed reserve
var embedded embed.FS

// Card is the part of a game that is not in the SGF.
type Card struct {
	Title string `toml:"title,omitempty"`
	Note  string `toml:"note,multiline,omitempty"`

	// Repeat says that a game is meant to come back, for the curator's check.
	Repeat bool `toml:"repeat,omitempty"`

	theme.Theme
}

// Game is one game ready to be shown.
type Game struct {
	Name string // file name without extension
	SGF  string
	Card Card
	Go   *goban.Game
}

// Title is the card's title, or the names of the players.
func (g *Game) Title() string {
	if g.Card.Title != "" {
		return g.Card.Title
	}
	return g.Go.Info.Title()
}

// Load reads every game in a directory, sorted by name. A mistake in any file
// is an error that names it.
func Load(fsys fs.FS, dir string) ([]*Game, error) {
	names, err := fs.Glob(fsys, path.Join(dir, "*.sgf"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []*Game
	for _, name := range names {
		g, err := LoadOne(fsys, name)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// LoadOne reads a single game and its card.
func LoadOne(fsys fs.FS, name string) (*Game, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(name, ".sgf")
	g := &Game{Name: path.Base(base), SGF: string(data)}
	if g.Go, err = goban.Load(g.SGF); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	card, err := fs.ReadFile(fsys, base+".toml")
	if errors.Is(err, fs.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	if err := ParseCard(string(card), &g.Card); err != nil {
		return nil, fmt.Errorf("%s.toml: %w", base, err)
	}
	return g, nil
}

// ParseCard decodes and validates a card. Unlike a theme from a feed, one that
// is about to be published has to be right.
func ParseCard(data string, c *Card) error {
	md, err := toml.Decode(data, c)
	if err != nil {
		return err
	}
	c.Note = strings.TrimSpace(c.Note)
	if extra := md.Undecoded(); len(extra) > 0 {
		return fmt.Errorf("unknown setting %q", extra[0].String())
	}
	return c.Check()
}

// Check reports every mistake in a card's look.
func (c *Card) Check() error {
	errs := []error{c.Theme.Check()}
	for _, st := range render.Styles {
		if _, set := c.Styles[st.Name]; st.Unfinished && (set || c.Style == st.Name) {
			errs = append(errs, fmt.Errorf("the %s style is not finished, so games cannot use it yet", st.Name))
		}
	}
	return errors.Join(errs...)
}

// Builtin returns the reserve that is compiled into the program.
func Builtin() []*Game {
	list, err := Load(embedded, "reserve")
	if err != nil {
		panic(err) // caught by the tests
	}
	return list
}

// ForDay picks a game from a reserve by date alone. The games take turns in a
// fixed, shuffled order, which keeps repeats as far apart as they can be.
func ForDay(reserve []*Game, day time.Time) *Game {
	if len(reserve) == 0 {
		return nil
	}
	order := append([]*Game(nil), reserve...)
	key := func(g *Game) uint64 {
		h := fnv.New64a()
		h.Write([]byte(g.Name))
		return h.Sum64()
	}
	sort.Slice(order, func(i, j int) bool { return key(order[i]) < key(order[j]) })
	y, m, d := day.Date()
	n := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
	return order[n%len(order)]
}
