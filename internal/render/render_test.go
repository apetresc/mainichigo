package render

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/sky"
)

func game(t testing.TB) *goban.Game {
	t.Helper()
	data, err := os.ReadFile("testdata/lee-alphago-4.sgf")
	if err != nil {
		t.Fatal(err)
	}
	g, err := goban.Load(string(data))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func lightAt(hour int) sky.Light {
	return sky.At(time.Date(2026, 9, 20, hour+4, 0, 0, 0, time.UTC), sky.Place{Lat: 43.6, Lon: -79.4})
}

func resolve(t testing.TB, st *Style, set map[string]any) Values {
	t.Helper()
	v, errs := st.Resolve(set)
	if errs != nil {
		t.Fatal(errs)
	}
	return v
}

// variants are settings that exercise the interesting paths of each style.
var variants = map[string][]map[string]any{
	"classic": {nil, {"shadow": 1.0, "night_color": "#102030", "size": 0.9}},
	"kaya":    {nil, {"tilt": 0.0, "light": "window"}, {"tilt": 60.0, "size": 2.0, "x": 0.1, "light": "plain"}},
	"ink":     {nil, {"paper": "#1b2233", "ink": "#e8dfc8", "y": -0.1}},
	"relief":  {nil, {"stones": false}},
}

func each(t *testing.T, f func(t *testing.T, st *Style, v Values)) {
	for _, st := range Styles {
		if len(variants[st.Name]) == 0 {
			t.Errorf("no test variants for style %s", st.Name)
		}
		for i, set := range variants[st.Name] {
			t.Run(fmt.Sprintf("%s/%d", st.Name, i), func(t *testing.T) {
				t.Parallel()
				f(t, st, resolve(t, st, set))
			})
		}
	}
}

// A rectangle drawn on its own must match the same pixels of a full drawing.
func TestPartialDrawMatchesFull(t *testing.T) {
	g := game(t)
	each(t, func(t *testing.T, st *Style, v Values) {
		s := &Scene{Pos: g.At(100), Light: lightAt(9), W: 320, H: 200}
		p := st.New(s, v)
		full := p.Image(s)
		part := image.NewRGBA(full.Rect)
		copy(part.Pix, full.Pix)
		r := image.Rect(37, 21, 211, 133)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			clear(part.Pix[part.PixOffset(r.Min.X, y):part.PixOffset(r.Max.X, y)])
		}
		p.Draw(s, Surface{Pix: part.Pix, Stride: part.Stride}, r)
		if !bytes.Equal(full.Pix, part.Pix) {
			t.Error("partial drawing differs from full drawing")
		}
	})
}

// Whatever a move changes must lie inside the area the style says it does,
// or old stones would be left behind on screen.
func TestDirtyCoversEveryChange(t *testing.T) {
	g := game(t)
	each(t, func(t *testing.T, st *Style, v Values) {
		for _, hour := range []int{8, 12, 18, 23} {
			for n := 60; n < 180; n += 17 {
				before := &Scene{Pos: g.At(n), Light: lightAt(hour), W: 384, H: 240}
				after := &Scene{Pos: g.At(n + 1), Light: before.Light, W: 384, H: 240}
				p, q := st.New(before, v), st.New(after, v)
				if q.Dirty == nil {
					return
				}
				var dirty []image.Rectangle
				for _, at := range Changed(before.Pos, after.Pos) {
					dirty = append(dirty, q.Dirty(at))
				}
				a, b := p.Image(before), q.Image(after)
				for i := 0; i < len(a.Pix); i += 4 {
					if !bytes.Equal(a.Pix[i:i+4], b.Pix[i:i+4]) {
						at := image.Pt(i/4%384, i/4/384)
						if !slices.ContainsFunc(dirty, func(r image.Rectangle) bool { return at.In(r) }) {
							t.Fatalf("hour %d move %d: %v changed outside %v", hour, n+1, at, dirty)
						}
					}
				}
			}
		}
	})
}

func TestExtremes(t *testing.T) {
	for _, st := range Styles {
		t.Run(st.Name, func(t *testing.T) {
			t.Parallel()
			var lo, hi = map[string]any{}, map[string]any{}
			for _, p := range st.Params {
				if p.Kind == Number {
					lo[p.Key], hi[p.Key] = p.Min, p.Max
				}
			}
			for _, sgf := range []string{"(;SZ[2];B[aa])", "(;SZ[9];B[ee];W[])", "(;SZ[13];B[aa];W[mm])", "(;SZ[25];B[yy])"} {
				g, err := goban.Load(sgf)
				if err != nil {
					t.Fatal(err)
				}
				for _, set := range []map[string]any{nil, lo, hi} {
					for _, size := range []image.Point{{1, 1}, {97, 31}, {40, 160}} {
						s := &Scene{Pos: g.At(1), Light: lightAt(6), W: size.X, H: size.Y}
						st.New(s, resolve(t, st, set)).Image(s)
					}
				}
			}
		})
	}
}

// Reference values were measured from kqr's original sketch, run in Processing
// 4.5.8 on the same position at 1920x1080.
func TestClassicMatchesTheOriginal(t *testing.T) {
	s := &Scene{Pos: game(t).At(120), Light: sky.Studio, W: 1920, H: 1080}
	img := classic.New(s, resolve(t, classic, nil)).Image(s)
	for _, tc := range []struct {
		r      image.Rectangle
		mean   [3]float64
		spread float64 // standard deviation of red
	}{
		{image.Rect(100, 500, 140, 540), [3]float64{54.18, 44.53, 5.47}, 2.94},
		{image.Rect(1500, 540, 1540, 580), [3]float64{96.14, 78.95, 9.51}, 3.74},
		{image.Rect(700, 900, 900, 960), [3]float64{110.64, 90.90, 11.35}, 4.86},
	} {
		var sum [3]float64
		var sq float64
		n := float64(tc.r.Dx() * tc.r.Dy())
		for y := tc.r.Min.Y; y < tc.r.Max.Y; y++ {
			for x := tc.r.Min.X; x < tc.r.Max.X; x++ {
				px := img.Pix[img.PixOffset(x, y):]
				for i := range sum {
					sum[i] += float64(px[i]) / n
				}
				sq += float64(px[0]) * float64(px[0]) / n
			}
		}
		for i := range sum {
			if math.Abs(sum[i]-tc.mean[i]) > 1 {
				t.Errorf("%v: channel %d averages %.2f, the original %.2f", tc.r, i, sum[i], tc.mean[i])
			}
		}
		if sd := math.Sqrt(sq - sum[0]*sum[0]); math.Abs(sd-tc.spread) > 0.5 {
			t.Errorf("%v: grain spread is %.2f, the original %.2f", tc.r, sd, tc.spread)
		}
	}
}

// Grain that is mostly dark specks makes white stones look dirty.
func TestWhiteStonesHaveEvenGrain(t *testing.T) {
	g, err := goban.Load("(;SZ[19];B[pp];W[jj])")
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []image.Point{{1920, 1080}, {3840, 2160}} {
		s := &Scene{Pos: g.At(2), Light: sky.Studio, W: size.X, H: size.Y}
		img := classic.New(s, resolve(t, classic, map[string]any{"mark": false})).Image(s)
		var red []float64
		var mean, sq, cube float64
		for y := size.Y/2 - 10; y < size.Y/2+10; y++ {
			for x := size.X/2 - 10; x < size.X/2+10; x++ {
				red = append(red, float64(img.Pix[img.PixOffset(x, y)]))
				mean += red[len(red)-1] / 400
			}
		}
		for _, v := range red {
			sq += (v - mean) * (v - mean) / 400
			cube += (v - mean) * (v - mean) * (v - mean) / 400
		}
		sd := math.Sqrt(sq)
		if math.Abs(mean-244) > 1 {
			t.Errorf("%v: red averages %.2f, not 244", size, mean)
		}
		if sd < 4.5 || sd > 8.5 {
			t.Errorf("%v: grain spread is %.2f", size, sd)
		}
		if skew := cube / (sd * sd * sd); math.Abs(skew) > 0.35 {
			t.Errorf("%v: grain leans to one side, skewness %.2f", size, skew)
		}
	}
}

// With an even number of pixels between lines, the seam between two points runs
// through the middle of a pixel, which both stones partly cover.
func TestTouchingStonesMeet(t *testing.T) {
	g, err := goban.Load("(;SZ[19]AB[dd][ed][de]AW[pp][qp][pq];B[jj])")
	if err != nil {
		t.Fatal(err)
	}
	v := resolve(t, classic, map[string]any{"grain": 0.0, "vignette": 0.0})
	for _, size := range []image.Point{{1366, 768}, {1920, 1080}, {3840, 2160}} {
		s := &Scene{Pos: g.At(0), Light: sky.Studio, W: size.X, H: size.Y}
		img := classic.New(s, v).Image(s)
		l := newLayout(s, v)
		half := int(l.cell) / 2
		differ := func(a, b int) bool { return a-b > 2 || b-a > 2 } // more than dithering does
		if int(l.cell)%2 != 0 {
			t.Fatalf("%v: the lines are %v pixels apart, which does not test the seam", size, l.cell)
		}
		for _, at := range []int{3, 15} {
			px, py := l.point(at, at)
			x, y := int(px), int(py)
			red := func(dx, dy int) int { return int(img.Pix[img.PixOffset(x+dx, y+dy)]) }
			stone := red(half/2, half/2)
			for _, seam := range []int{red(half, 0), red(0, half)} {
				if differ(seam, stone) {
					t.Errorf("%v: red is %d between the stones at %d and %d inside them", size, seam, at, stone)
				}
			}
			// The free sides must be as round as each other. The corner stone
			// of each group has neighbours only to the right and below.
			for i := -half / 2; i <= half/2; i++ {
				right, below := red(3*half, i), red(i, 3*half)
				left, above := red(-half, i), red(i, -half)
				if differ(left, right) || differ(above, below) {
					t.Fatalf("%v: the stones at %d are lopsided: left %d, right %d, above %d, below %d", size, at, left, right, above, below)
				}
			}
		}
	}
}

func TestResolve(t *testing.T) {
	v, errs := classic.Resolve(
		map[string]any{"color": "#111111", "grain": "2"},
		map[string]any{"color": "#222222", "size": 99.0, "nonsense": 1, "mark": "false"},
	)
	if v.Str("color") != "#222222" || v.Num("grain") != 2 || v.On("mark") || v.Num("size") != 19.0/30 {
		t.Errorf("resolved to %v", v)
	}
	if len(errs) != 2 {
		t.Errorf("want complaints about size and nonsense, got %v", errs)
	}
}

func BenchmarkStyles(b *testing.B) {
	g := game(b)
	for _, st := range Styles {
		b.Run(st.Name, func(b *testing.B) {
			s := &Scene{Pos: g.At(150), Light: lightAt(9), W: 1920, H: 1080}
			v := resolve(b, st, nil)
			img := image.NewRGBA(image.Rect(0, 0, s.W, s.H))
			for b.Loop() {
				st.New(s, v).Draw(s, Surface{Pix: img.Pix, Stride: img.Stride}, img.Rect)
			}
		})
	}
}

// However a canvas gets to a frame, it must end up with exactly the pixels
// that drawing the frame from scratch would give.
func TestCanvasMatchesFreshDrawing(t *testing.T) {
	g := game(t)
	each(t, func(t *testing.T, st *Style, v Values) {
		frame := func(n, hour int) Frame { return Frame{Pos: g.At(n), Light: lightAt(hour), Style: st, Values: v} }
		c := &Canvas{W: 256, H: 160, Order: BGRX, Pix: make([]byte, 256*160*4), Stride: 256 * 4}
		for i, f := range []Frame{frame(10, 9), frame(11, 9), frame(11, 9), frame(40, 9), frame(41, 13), frame(3, 13)} {
			patched := *c
			patched.Pix = bytes.Clone(c.Pix)
			patched.Apply(patched.Diff(f))
			areas := c.Update(f)
			if !bytes.Equal(c.Pix, patched.Pix) {
				t.Fatalf("step %d: patching differs from updating", i)
			}
			total := 0
			for _, r := range areas {
				total += size(r)
			}
			if i == 2 && total > 0 {
				t.Errorf("nothing changed, but %v was redrawn", areas)
			}
			if i == 1 && f.Style.New(f.Scene(9, 9), v).Dirty != nil && total > 256*160/4 {
				t.Errorf("one move redrew %v", areas)
			}
			fresh := &Canvas{W: 256, H: 160, Order: BGRX, Pix: make([]byte, 256*160*4), Stride: 256 * 4}
			fresh.Update(f)
			if !bytes.Equal(c.Pix, fresh.Pix) {
				t.Fatalf("step %d: updated canvas differs from a fresh one", i)
			}
		}
	})
}

// However far it tilts, a board has as much floor above it as below.
func TestKayaIsCentred(t *testing.T) {
	const w, h = 480, 320
	for _, tilt := range []float64{0, 20, 38, 65} {
		v, errs := kaya.Resolve(map[string]any{"size": 0.8, "tilt": tilt, "floor": "#000000", "light": "plain", "grain": 0.0, "vignette": 0.0})
		if errs != nil {
			t.Fatal(errs)
		}
		g, err := goban.Load("(;SZ[19];B[aa])")
		if err != nil {
			t.Fatal(err)
		}
		c := NewCanvas(w, h, RGBA)
		c.Update(Frame{Pos: g.At(0), Light: sky.Studio, Style: kaya, Values: v})
		wood := func(y int) bool { return c.Pix[y*c.Stride+w/2*4] > 8 }
		above, below := 0, 0
		for above < h && !wood(above) {
			above++
		}
		for below < h && !wood(h-1-below) {
			below++
		}
		if above == 0 || above == h || above-below > 1 || below-above > 1 {
			t.Errorf("tilt %v: %d rows of floor above the board, %d below", tilt, above, below)
		}
	}
}
