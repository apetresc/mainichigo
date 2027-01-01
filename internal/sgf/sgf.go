// Package sgf reads the Smart Game Format, the usual file format for Go game
// records. It parses the whole tree but is built for replaying the main line.
//
// Real-world SGF is messy, so the parser is lenient: it accepts lowercase
// letters in property names (FF[3]), junk before the first game, missing
// closing parentheses, and unescaped oddities. It only fails when there is no
// game to be found.
package sgf

import (
	"errors"
	"strconv"
	"strings"
)

// Node is one node of the game tree. Properties map to one or more raw values.
type Node struct {
	Props    map[string][]string
	Children []*Node
}

// Get returns the first value of a property, or "".
func (n *Node) Get(id string) string {
	if v := n.Props[id]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// ErrNoGame means the input held no game tree at all.
var ErrNoGame = errors.New("sgf: no game record found")

// maxNodes bounds how much an untrusted file can make us allocate.
const maxNodes = 200_000

// Parse returns the root node of the first game in the data.
func Parse(data string) (*Node, error) {
	data = strings.TrimPrefix(data, "\ufeff")
	p := &parser{s: data}
	// Skip any preamble (mail headers, stray text) up to the first "(;".
	for {
		i := strings.IndexByte(p.s[p.i:], '(')
		if i < 0 {
			return nil, ErrNoGame
		}
		p.i += i + 1
		p.space()
		if p.peek() == ';' {
			break
		}
	}
	return p.tree()
}

type parser struct {
	s     string
	i     int
	nodes int
}

func (p *parser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *parser) space() {
	for p.i < len(p.s) && p.s[p.i] <= ' ' {
		p.i++
	}
}

// tree parses the contents of one "( ... )" group, the opening parenthesis
// already consumed. It keeps its own stack so that deep nesting in a hostile
// file cannot exhaust the goroutine stack.
func (p *parser) tree() (*Node, error) {
	var root, cur *Node
	var branches []*Node
	for {
		p.space()
		switch c := p.peek(); {
		case p.i >= len(p.s):
			if root == nil {
				return nil, ErrNoGame
			}
			return root, nil // unterminated, but we have what there is
		case c == '(':
			p.i++
			branches = append(branches, cur)
		case c == ')':
			p.i++
			if len(branches) == 0 {
				if root == nil {
					return nil, ErrNoGame
				}
				return root, nil
			}
			cur = branches[len(branches)-1]
			branches = branches[:len(branches)-1]
		case c == ';':
			p.i++
			if p.nodes++; p.nodes > maxNodes {
				return nil, errors.New("sgf: game tree is too large")
			}
			n := &Node{Props: map[string][]string{}}
			p.props(n)
			if cur == nil {
				if root != nil {
					return root, nil
				}
				root = n
			} else {
				cur.Children = append(cur.Children, n)
			}
			cur = n
		default:
			p.i++ // stray character between nodes
		}
	}
}

func (p *parser) props(n *Node) {
	for {
		p.space()
		var id []byte
		for p.i < len(p.s) {
			c := p.s[p.i]
			if c >= 'A' && c <= 'Z' {
				id = append(id, c)
			} else if c < 'a' || c > 'z' {
				break
			}
			p.i++
		}
		p.space()
		if p.peek() != '[' {
			return
		}
		for p.peek() == '[' {
			p.i++
			n.Props[string(id)] = append(n.Props[string(id)], p.value())
			p.space()
		}
	}
}

func (p *parser) value() string {
	start := p.i
	var b strings.Builder
	escaped := false
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == ']' {
			if !escaped {
				v := p.s[start:p.i]
				p.i++
				return v
			}
			v := b.String()
			p.i++
			return v
		}
		if c == '\\' && p.i+1 < len(p.s) {
			if !escaped {
				escaped = true
				b.WriteString(p.s[start:p.i])
			}
			p.i++
			c = p.s[p.i]
			if c == '\n' || c == '\r' { // soft line break: drop it
				p.i++
				if d := p.peek(); (d == '\n' || d == '\r') && d != c {
					p.i++
				}
				continue
			}
		}
		if escaped {
			b.WriteByte(c)
		}
		p.i++
	}
	if escaped {
		return b.String()
	}
	return p.s[start:p.i]
}

// MainLine walks first children from the root.
func (n *Node) MainLine() []*Node {
	var line []*Node
	for n != nil {
		line = append(line, n)
		if len(n.Children) == 0 {
			break
		}
		n = n.Children[0]
	}
	return line
}

// Size returns the board size from SZ, defaulting to 19. Rectangular boards
// report ok == false.
func (n *Node) Size() (size int, ok bool) {
	s := strings.TrimSpace(n.Get("SZ"))
	if s == "" {
		return 19, true
	}
	if a, b, rect := strings.Cut(s, ":"); rect {
		if a != b {
			return 0, false
		}
		s = a
	}
	v, err := strconv.Atoi(s)
	return v, err == nil && v >= 2 && v <= 25
}

// Point decodes a coordinate such as "pd" to zero-based column and row.
func Point(v string) (x, y int, ok bool) {
	v = strings.TrimSpace(v)
	if len(v) != 2 {
		return 0, 0, false
	}
	x, y = letter(v[0]), letter(v[1])
	return x, y, x >= 0 && y >= 0
}

func letter(c byte) int {
	switch {
	case c >= 'a' && c <= 'z':
		return int(c - 'a')
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 26
	}
	return -1
}

// Points expands a list of points, including FF[4] rectangles like "aa:cc".
func Points(values []string) [][2]int {
	var out [][2]int
	for _, v := range values {
		a, b, rect := strings.Cut(v, ":")
		x0, y0, ok := Point(a)
		if !ok {
			continue
		}
		x1, y1 := x0, y0
		if rect {
			if x1, y1, ok = Point(b); !ok {
				continue
			}
		}
		for y := min(y0, y1); y <= max(y0, y1); y++ {
			for x := min(x0, x1); x <= max(x0, x1); x++ {
				out = append(out, [2]int{x, y})
			}
		}
	}
	return out
}

// Info is the human-readable description of a game.
type Info struct {
	Black, White         string
	BlackRank, WhiteRank string
	Event, Round         string
	Date, Place, Result  string
	Rules, Komi          string
	Handicap             string
	Name, Comment        string
}

// Info collects the game-info properties of a root node.
func (n *Node) Info() Info {
	g := func(id string) string {
		return strings.Join(strings.Fields(strings.ToValidUTF8(n.Get(id), "\ufffd")), " ")
	}
	return Info{
		Black: g("PB"), White: g("PW"), BlackRank: g("BR"), WhiteRank: g("WR"),
		Event: g("EV"), Round: g("RO"), Date: g("DT"), Place: g("PC"),
		Rules: g("RU"), Komi: g("KM"), Handicap: g("HA"),
		Result: g("RE"), Name: g("GN"), Comment: strings.TrimSpace(n.Get("GC")),
	}
}

// Outcome puts the result in words: "Black won by 2.5 points". It returns the
// result as written if that does not follow the standard.
func (i Info) Outcome() string {
	r := strings.TrimSpace(i.Result)
	switch strings.ToLower(r) {
	case "0", "draw", "jigo":
		return "A draw"
	case "void":
		return "No result"
	case "?":
		return ""
	}
	side, how, ok := strings.Cut(r, "+")
	who := map[string]string{"b": "Black", "w": "White"}[strings.ToLower(side)]
	if !ok || who == "" {
		return r
	}
	switch strings.ToLower(how) {
	case "":
		return who + " won"
	case "r", "resign", "resignation":
		return who + " won by resignation"
	case "t", "time":
		return who + " won on time"
	case "f", "forfeit":
		return who + " won by forfeit"
	}
	margin, err := strconv.ParseFloat(how, 64)
	switch {
	case err != nil || margin <= 0 || margin > 400:
		return r
	case margin == 1:
		return who + " won by 1 point"
	}
	return who + " won by " + strconv.FormatFloat(margin, 'f', -1, 64) + " points"
}

// Title is a one-line name for the game: "Honinbo Shusaku vs Inoue Gennan".
func (i Info) Title() string {
	b, w := i.Black, i.White
	switch {
	case b == "" && w == "":
		if i.Name != "" {
			return i.Name
		}
		if i.Event != "" {
			return i.Event
		}
		return "Untitled game"
	case b == "":
		b = "Unknown"
	case w == "":
		w = "Unknown"
	}
	return b + " vs " + w
}
