// Package curve decides how a game is spread over a day. A curve maps the
// fraction of the day that has passed to the fraction of the game to show.
package curve

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Curve is a non-decreasing map from [0,1] to [0,1].
type Curve struct {
	spec string
	f    func(float64) float64
}

func (c Curve) String() string { return c.spec }

// Linear plays moves at an even pace from midnight to midnight.
var Linear = Curve{"linear", func(t float64) float64 { return t }}

// Parse reads a curve specification:
//
//	linear                         evenly from midnight to midnight
//	sigmoid                        most of the game between 9:00 and 21:00
//	linear 09:00-18:00             the same shapes, squeezed into a window
//	sigmoid 08:00-23:00
//	09:00 0%, 12:00 40%, 18:00 100%  straight lines between your own points
func Parse(spec string) (Curve, error) {
	spec = strings.Join(strings.Fields(spec), " ")
	if spec == "" {
		return Linear, nil
	}
	if strings.Contains(spec, "%") {
		return parsePoints(spec)
	}
	name, window, _ := strings.Cut(spec, " ")
	var f func(float64) float64
	switch name {
	case "linear":
		f = Linear.f
	case "sigmoid":
		// The original's constants, rescaled so it starts at exactly 0 and
		// ends at exactly 1; otherwise the last move or two never appear.
		s := func(t float64) float64 { return 1 / (1 + math.Exp(-12*t+6)) }
		lo, hi := s(0), s(1)
		f = func(t float64) float64 { return (s(t) - lo) / (hi - lo) }
	default:
		return Curve{}, fmt.Errorf("unknown curve %q (want linear, sigmoid, or points like \"09:00 0%%, 18:00 100%%\")", spec)
	}
	if window != "" {
		a, b, ok := strings.Cut(window, "-")
		from, err1 := clock(a)
		to, err2 := clock(b)
		if !ok || err1 != nil || err2 != nil || from >= to {
			return Curve{}, fmt.Errorf("curve window %q should look like 09:00-18:00", window)
		}
		inner := f
		f = func(t float64) float64 { return inner(clamp((t - from) / (to - from))) }
	}
	return Curve{spec, f}, nil
}

func parsePoints(spec string) (Curve, error) {
	type pt struct{ t, v float64 }
	var pts []pt
	for _, part := range strings.Split(spec, ",") {
		at, pct, ok := strings.Cut(strings.TrimSpace(part), " ")
		t, err := clock(at)
		v, err2 := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(pct), "%"), 64)
		if !ok || err != nil || err2 != nil || !(v >= 0 && v <= 100) {
			return Curve{}, fmt.Errorf("curve point %q should look like \"12:00 40%%\"", part)
		}
		pts = append(pts, pt{t, v / 100})
	}
	if !sort.SliceIsSorted(pts, func(i, j int) bool { return pts[i].t < pts[j].t }) {
		return Curve{}, fmt.Errorf("curve points must be in time order")
	}
	for i := 1; i < len(pts); i++ {
		if pts[i].t == pts[i-1].t || pts[i].v < pts[i-1].v {
			return Curve{}, fmt.Errorf("curve points must move forward: a game cannot run backwards")
		}
	}
	return Curve{spec, func(t float64) float64 {
		i := sort.Search(len(pts), func(i int) bool { return pts[i].t > t })
		switch i {
		case 0:
			return pts[0].v
		case len(pts):
			return pts[i-1].v
		}
		a, b := pts[i-1], pts[i]
		return a.v + (b.v-a.v)*(t-a.t)/(b.t-a.t)
	}}, nil
}

// clock parses "HH:MM" into a fraction of the day. 24:00 is allowed.
func clock(s string) (float64, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hh, err := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err != nil || err2 != nil || hh < 0 || mm < 0 || mm > 59 || hh*60+mm > 24*60 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	return float64(hh*60+mm) / (24 * 60), nil
}

func clamp(t float64) float64 { return max(0, min(1, t)) }

// Move returns how many of total moves are on the board at t. Every position,
// from the empty board to the final one, gets an equal share of the curve, so
// the finished game is on show for a while before the day ends.
func (c Curve) Move(t time.Time, total int) int {
	return c.move(DayFraction(t), total)
}

func (c Curve) move(day float64, total int) int {
	v := c.f(clamp(day))
	// The epsilon keeps 0.1+0.2 style rounding from delaying a move that is
	// due exactly now.
	return max(0, min(total, int(math.Floor(v*float64(total+1)+1e-9))))
}

// Next returns when the move count next changes on t's day, and false if the
// game has nothing left to show before midnight.
func (c Curve) Next(t time.Time, total int) (time.Time, bool) {
	now := c.Move(t, total)
	lo := secondOfDay(t)
	hi := 24*60*60 - 1
	if c.move(float64(hi)/86400, total) == now {
		return time.Time{}, false
	}
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if c.move(float64(mid)/86400, total) == now {
			lo = mid
		} else {
			hi = mid
		}
	}
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, hi, 0, t.Location()), true
}

// DayFraction is how far through the local day the wall clock is.
func DayFraction(t time.Time) float64 {
	return (float64(secondOfDay(t)) + float64(t.Nanosecond())/1e9) / 86400
}

func secondOfDay(t time.Time) int {
	h, m, s := t.Clock()
	return h*3600 + m*60 + s
}
