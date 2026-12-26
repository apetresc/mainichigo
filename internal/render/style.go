package render

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apetresc/mainichigo/internal/hue"
	"github.com/apetresc/mainichigo/internal/sky"
)

// Style is a way of drawing the board.
type Style struct {
	Name    string // what goes in the config file
	Summary string
	Params  []Param

	// Unfinished styles still work for anyone who names one in their own
	// config, but they are not listed anywhere, and no game may ask for one.
	Unfinished bool

	// New compiles a scene.
	New func(s *Scene, v Values) *Picture

	// Sky is how the light behaves over a day.
	Sky func(time.Time, sky.Place) sky.Light

	// FollowsLight reports whether the picture depends on the time of day
	// with these settings, and so needs redrawing between moves.
	FollowsLight func(v Values) bool
}

// Kind is the type of a style setting.
type Kind string

const (
	Number Kind = "number"
	Color  Kind = "color"
	Choice Kind = "choice"
	Toggle Kind = "toggle"
)

// Param is one setting of a style.
type Param struct {
	Key     string
	Kind    Kind
	Help    string
	Default any // float64, string or bool
	Min     float64
	Max     float64
	Choices []string
}

// Values holds a full, validated set of settings for one style.
type Values map[string]any

// Num returns a Number setting.
func (v Values) Num(key string) float64 { return v[key].(float64) }

// Str returns a Choice setting, or a Color as written.
func (v Values) Str(key string) string { return v[key].(string) }

// On returns a Toggle setting.
func (v Values) On(key string) bool { return v[key].(bool) }

// Color returns a Color setting; ok is false if it is unset ("").
func (v Values) Color(key string) (c hue.RGB, ok bool) {
	s := v.Str(key)
	if s == "" {
		return c, false
	}
	return hue.MustHex(s), true
}

// check converts a value from TOML, RSS or JSON to the parameter's own type.
// Strings are accepted for every kind, since that is all RSS has.
func (p Param) check(raw any) (any, error) {
	s, isString := raw.(string)
	s = strings.TrimSpace(s)
	switch p.Kind {
	case Number:
		var f float64
		switch n := raw.(type) {
		case float64:
			f = n
		case int64:
			f = float64(n)
		case int:
			f = float64(n)
		case string:
			var err error
			if f, err = strconv.ParseFloat(s, 64); err != nil {
				return nil, fmt.Errorf("%s: %q is not a number", p.Key, s)
			}
		default:
			return nil, fmt.Errorf("%s should be a number", p.Key)
		}
		if math.IsNaN(f) || f < p.Min || f > p.Max {
			return nil, fmt.Errorf("%s: %v is outside %v to %v", p.Key, raw, p.Min, p.Max)
		}
		return f, nil
	case Toggle:
		if b, ok := raw.(bool); ok {
			return b, nil
		}
		if b, err := strconv.ParseBool(s); isString && err == nil {
			return b, nil
		}
		return nil, fmt.Errorf("%s should be true or false", p.Key)
	case Color:
		if !isString {
			return nil, fmt.Errorf("%s should be a colour like \"#826904\"", p.Key)
		}
		if s == "" && p.Default == "" {
			return "", nil
		}
		if _, err := hue.Hex(s); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Key, err)
		}
		return s, nil
	case Choice:
		for _, c := range p.Choices {
			if isString && s == c {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%s should be one of %s", p.Key, strings.Join(p.Choices, ", "))
	}
	panic("render: unknown kind " + p.Kind)
}

// Resolve layers settings over the style's defaults, later layers winning.
// Bad settings are skipped and reported, never fatal.
func (st *Style) Resolve(layers ...map[string]any) (Values, []error) {
	v := Values{}
	known := map[string]Param{}
	for _, p := range st.Params {
		v[p.Key] = p.Default
		known[p.Key] = p
	}
	var errs []error
	for _, layer := range layers {
		keys := make([]string, 0, len(layer))
		for k := range layer {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p, ok := known[k]
			if !ok {
				errs = append(errs, fmt.Errorf("style %s has no setting %q", st.Name, k))
				continue
			}
			c, err := p.check(layer[k])
			if err != nil {
				errs = append(errs, fmt.Errorf("style %s: %w", st.Name, err))
				continue
			}
			v[k] = c
		}
	}
	return v, errs
}

// Styles lists every built-in style, the default first.
var Styles = []*Style{classic, kaya, ink, relief}

// Finished lists the styles to offer people, the default first.
func Finished() []*Style {
	var out []*Style
	for _, s := range Styles {
		if !s.Unfinished {
			out = append(out, s)
		}
	}
	return out
}

// Find returns a style by name, finished or not.
func Find(name string) (*Style, error) {
	for _, s := range Styles {
		if s.Name == name {
			return s, nil
		}
	}
	var names []string
	for _, s := range Finished() {
		names = append(names, s.Name)
	}
	return nil, fmt.Errorf("unknown style %q (have %s)", name, strings.Join(names, ", "))
}

// common returns the settings every style shares, with this style's defaults,
// followed by its own.
func common(size, grain, vignette float64, own ...Param) []Param {
	return append([]Param{
		{Key: "size", Kind: Number, Default: size, Min: 0.2, Max: 4, Help: "Board size relative to the short side of the screen. Above 1 it runs off the edges."},
		{Key: "x", Kind: Number, Default: 0.0, Min: -1, Max: 1, Help: "Shift the board sideways, as a fraction of the screen width."},
		{Key: "y", Kind: Number, Default: 0.0, Min: -1, Max: 1, Help: "Shift the board down, as a fraction of the screen height."},
		{Key: "mark", Kind: Toggle, Default: true, Help: "Mark the last move."},
		{Key: "grain", Kind: Number, Default: grain, Min: 0, Max: 4, Help: "Film grain."},
		{Key: "vignette", Kind: Number, Default: vignette, Min: 0, Max: 1.5, Help: "How dark the corners get."},
	}, own...)
}

// layout places a flat board on the screen.
type layout struct {
	n      int
	cell   float64 // pixels between neighbouring lines
	x0, y0 float64 // centre of the top-left point
}

// newLayout centres the board. The spacing is a whole number of pixels and
// points sit at pixel centres, so that every line is equally sharp.
func newLayout(s *Scene, v Values) layout {
	n := s.Pos.Size
	cell := max(2, math.Round(v.Num("size")*float64(min(s.W, s.H))/float64(n)))
	origin := func(length int, shift float64) float64 {
		return math.Floor(float64(length)*(0.5+shift)-cell*float64(n-1)/2) + 0.5
	}
	return layout{n, cell, origin(s.W, v.Num("x")), origin(s.H, v.Num("y"))}
}

func (l layout) point(x, y int) (px, py float64) {
	return l.x0 + float64(x)*l.cell, l.y0 + float64(y)*l.cell
}

// nearest returns the point closest to a pixel, which may be off the board.
func (l layout) nearest(px, py float64) (x, y int) {
	return int(math.Floor((px-l.x0)/l.cell + 0.5)), int(math.Floor((py-l.y0)/l.cell + 0.5))
}
