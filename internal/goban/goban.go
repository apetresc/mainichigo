// Package goban replays a game record into board positions.
package goban

import (
	"errors"
	"fmt"
	"strings"

	"github.com/apetresc/mainichigo/internal/sgf"
)

// Color is the state of one point on the board.
type Color int8

// White is negative so that influence sums and "opponent of" are arithmetic.
const (
	White Color = -1
	Empty Color = 0
	Black Color = 1
)

// Move is one step of a game: a stone, a pass, or a bare setup change.
type Move struct {
	Color Color
	X, Y  int
	Pass  bool

	// Setup stones added or removed before the move (AB/AW/AE).
	setup []setupStone
}

type setupStone struct {
	x, y int
	c    Color
}

// Game is a replayable main line.
type Game struct {
	Size  int
	Info  sgf.Info
	Moves []Move

	start []setupStone // handicap or problem position
}

// Load parses an SGF record and prepares it for replay.
func Load(data string) (*Game, error) {
	root, err := sgf.Parse(data)
	if err != nil {
		return nil, err
	}
	if gm := root.Get("GM"); gm != "" && gm != "1" {
		return nil, fmt.Errorf("sgf: GM[%s] is not a game of Go", gm)
	}
	size, ok := root.Size()
	if !ok {
		return nil, fmt.Errorf("sgf: unsupported board size %q", root.Get("SZ"))
	}
	g := &Game{Size: size, Info: root.Info()}

	var pending []setupStone
	for _, n := range root.MainLine() {
		for _, s := range []struct {
			id string
			c  Color
		}{{"AE", Empty}, {"AB", Black}, {"AW", White}} {
			for _, p := range sgf.Points(n.Props[s.id]) {
				if p[0] < size && p[1] < size {
					pending = append(pending, setupStone{p[0], p[1], s.c})
				}
			}
		}
		// A node should hold one move; some old records put two in one.
		for _, s := range []struct {
			id string
			c  Color
		}{{"B", Black}, {"W", White}} {
			v, has := n.Props[s.id]
			if !has {
				continue
			}
			m := Move{Color: s.c}
			x, y, ok := sgf.Point(v[0])
			if !ok || x >= size || y >= size { // "", or "tt" on boards up to 19
				m.Pass = true
			} else {
				m.X, m.Y = x, y
			}
			if len(g.Moves) == 0 {
				g.start = append(g.start, pending...)
			} else {
				m.setup = pending
			}
			pending = nil
			g.Moves = append(g.Moves, m)
		}
	}
	if len(g.Moves) == 0 {
		return nil, errors.New("sgf: the record has no moves")
	}
	return g, nil
}

// Position is the board after some number of moves.
type Position struct {
	Size   int
	Number int     // moves played
	Points []Color // row-major, Size*Size

	// Last is the most recent stone, if it is still on the board.
	Last    [2]int
	HasLast bool
}

// At returns the colour of a point; anything off the board is Empty.
func (p *Position) At(x, y int) Color {
	if x < 0 || y < 0 || x >= p.Size || y >= p.Size {
		return Empty
	}
	return p.Points[y*p.Size+x]
}

// At replays the first n moves. n is clamped to the length of the game.
func (g *Game) At(n int) *Position {
	n = max(0, min(n, len(g.Moves)))
	p := &Position{Size: g.Size, Number: n, Points: make([]Color, g.Size*g.Size)}
	place := func(ss []setupStone) {
		for _, s := range ss {
			p.Points[s.y*g.Size+s.x] = s.c
		}
	}
	place(g.start)
	for _, m := range g.Moves[:n] {
		place(m.setup)
		if m.Pass {
			continue
		}
		p.play(m.X, m.Y, m.Color)
		p.Last, p.HasLast = [2]int{m.X, m.Y}, true
	}
	if p.HasLast && p.At(p.Last[0], p.Last[1]) == Empty {
		p.HasLast = false
	}
	return p
}

// play puts a stone down and removes whatever it captures. Records are replayed
// as written, so an illegal move is not an error; SGF asks for exactly that.
func (p *Position) play(x, y int, c Color) {
	p.Points[y*p.Size+x] = c
	captured := false
	for _, d := range dirs {
		if p.At(x+d[0], y+d[1]) == -c {
			captured = p.removeIfDead(x+d[0], y+d[1]) || captured
		}
	}
	if !captured {
		p.removeIfDead(x, y) // suicide, legal under a few rulesets
	}
}

var dirs = [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}

func (p *Position) removeIfDead(x, y int) bool {
	c := p.At(x, y)
	seen := make([]bool, len(p.Points))
	group := []int{y*p.Size + x}
	seen[group[0]] = true
	for i := 0; i < len(group); i++ {
		gx, gy := group[i]%p.Size, group[i]/p.Size
		for _, d := range dirs {
			nx, ny := gx+d[0], gy+d[1]
			if nx < 0 || ny < 0 || nx >= p.Size || ny >= p.Size {
				continue
			}
			k := ny*p.Size + nx
			switch {
			case p.Points[k] == Empty:
				return false
			case p.Points[k] == c && !seen[k]:
				seen[k] = true
				group = append(group, k)
			}
		}
	}
	for _, k := range group {
		p.Points[k] = Empty
	}
	return true
}

// SGF writes the game back out as a clean record: the main line and the facts
// about the game, without comments, variations or markup.
func (g *Game) SGF() string {
	var b strings.Builder
	esc := strings.NewReplacer("\\", "\\\\", "]", "\\]")
	prop := func(id, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%s[%s]", id, esc.Replace(v))
		}
	}
	setup := func(ss []setupStone) {
		for _, k := range []struct {
			id string
			c  Color
		}{{"AE", Empty}, {"AB", Black}, {"AW", White}} {
			first := true
			for _, s := range ss {
				if s.c != k.c {
					continue
				}
				if first {
					b.WriteString(k.id)
					first = false
				}
				fmt.Fprintf(&b, "[%c%c]", 'a'+s.x, 'a'+s.y)
			}
		}
	}
	i := g.Info
	fmt.Fprintf(&b, "(;GM[1]FF[4]CA[UTF-8]SZ[%d]\n", g.Size)
	for _, p := range [][2]string{
		{"PB", i.Black}, {"BR", i.BlackRank}, {"PW", i.White}, {"WR", i.WhiteRank},
		{"GN", i.Name}, {"EV", i.Event}, {"RO", i.Round}, {"DT", i.Date}, {"PC", i.Place},
		{"RU", i.Rules}, {"HA", i.Handicap}, {"KM", i.Komi}, {"RE", i.Result},
	} {
		prop(p[0], p[1])
	}
	setup(g.start)
	for n, m := range g.Moves {
		if n%12 == 0 {
			b.WriteByte('\n')
		}
		if len(m.setup) > 0 {
			b.WriteByte(';')
			setup(m.setup)
		}
		c := "B"
		if m.Color == White {
			c = "W"
		}
		if m.Pass {
			fmt.Fprintf(&b, ";%s[]", c)
		} else {
			fmt.Fprintf(&b, ";%s[%c%c]", c, 'a'+m.X, 'a'+m.Y)
		}
	}
	b.WriteString(")\n")
	return b.String()
}
