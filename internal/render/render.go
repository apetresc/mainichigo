// Package render draws Go positions.
//
// A style turns a scene into a Picture: a pure function from pixel coordinates
// to colour, much like a fragment shader. Nothing is drawn onto anything else,
// so rows can be computed in any order on any number of cores, a small
// rectangle can be redrawn on its own when a stone is played, and the only
// memory needed is the output buffer.
package render

import (
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/hue"
	"github.com/apetresc/mainichigo/internal/sky"
)

// Scene is everything that decides what a frame looks like, besides the
// style's own settings.
type Scene struct {
	Pos   *goban.Position
	Light sky.Light
	W, H  int // size of the whole picture in physical pixels
}

// Scale is the number of physical pixels per pixel of a 1080-line screen.
// Line widths and grain are designed at 1080 lines and multiplied by it.
func (s *Scene) Scale() float64 { return float64(min(s.W, s.H)) / 1080 }

// Picture is a scene compiled by a style, ready to evaluate.
type Picture struct {
	// Row fills dst with sRGB-encoded colours for the pixels starting at
	// (x0, y). It must be safe for concurrent use, and each pixel must depend
	// only on its position.
	Row func(dst []hue.RGB, x0, y int)

	Grain    float64 // film grain strength; 1 is the classic look
	Tint     hue.RGB // colour the grain leans towards
	Pale     hue.RGB // colour of the white stones, if they get even grain; see finish.even
	Vignette float64 // how dark the corners get; 1 is black

	// Dirty returns the pixels that can change when the given point of the
	// board does. Nil means all of them.
	Dirty func(point [2]int) image.Rectangle
}

// Order is the byte order of a pixel in memory.
type Order int

const (
	RGBA Order = iota // image.RGBA, canvas ImageData
	BGRX              // XRGB8888 on little-endian machines: Wayland, X11
)

// Surface is memory to draw into. It may hold only part of the picture.
type Surface struct {
	Pix    []byte
	Stride int
	Order  Order
	At     image.Point // where in the picture the first pixel is
}

// Draw evaluates the part of the picture inside r.
func (p *Picture) Draw(s *Scene, to Surface, r image.Rectangle) {
	r = r.Intersect(image.Rect(0, 0, s.W, s.H))
	if r.Empty() {
		return
	}
	const band = 8
	var next atomic.Int64
	next.Store(int64(r.Min.Y))
	work := func() {
		row := make([]hue.RGB, r.Dx())
		f := newFinish(p, s)
		for {
			y0 := int(next.Add(band)) - band
			if y0 >= r.Max.Y {
				return
			}
			for y := y0; y < min(y0+band, r.Max.Y); y++ {
				p.Row(row, r.Min.X, y)
				f.row(row, r.Min.X, y, to.Pix[(y-to.At.Y)*to.Stride+(r.Min.X-to.At.X)*4:], to.Order)
			}
		}
	}
	workers := min(runtime.GOMAXPROCS(0), (r.Dy()+band-1)/band)
	if workers == 1 {
		work()
		return
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(work)
	}
	wg.Wait()
}

// Image draws the whole picture into a new image.
func (p *Picture) Image(s *Scene) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, s.W, s.H))
	p.Draw(s, Surface{Pix: img.Pix, Stride: img.Stride}, img.Rect)
	return img
}

// finish applies grain, vignette and dithering on the way to 8 bits.
type finish struct {
	grain, dev float64
	tint       hue.RGB
	vignette   float64

	// Colours whose luma is between pale0 and pale1 go over to even grain.
	// Equal bounds turn it off.
	pale0, pale1, evenDev float64

	cx, cy, r2 float64
}

func newFinish(p *Picture, s *Scene) *finish {
	cx, cy := float64(s.W)/2, float64(s.H)/2
	f := &finish{
		grain: p.Grain,
		// Grain is one pixel wide at every resolution, so that it stays crisp.
		// On a dense screen the eye averages more pixels together and the
		// noise would fade; making it stronger in proportion cancels that.
		dev:      p.Grain * s.Scale(),
		tint:     p.Tint,
		vignette: p.Vignette,
		cx:       cx, cy: cy, r2: cx*cx + cy*cy,
	}
	if ground, pale := luma(p.Tint), luma(p.Pale); pale > ground {
		// The faint lines of the board stay below the first bound.
		f.pale0 = ground + 0.4*(pale-ground)
		f.pale1 = ground + 0.8*(pale-ground)
		// At 1080 lines this is about as strong as kqr's grain. In full
		// proportion to the resolution it would look rough on a pale stone.
		f.evenDev = 0.053 * p.Grain * math.Sqrt(s.Scale())
	}
	return f
}

// Mean mix amounts of the three noise passes in kqr's sketch, which blends
// each pixel with random colour, random grey and the board colour in turn.
const (
	chroma = 0.025 * 2
	grey   = 0.025 * 4
	board  = 0.025 * 1
)

func (f *finish) row(row []hue.RGB, x0, y int, out []byte, order Order) {
	dy := float64(y) + 0.5 - f.cy
	for i, c := range row {
		x := x0 + i
		h := noise64(x, y)
		if f.grain > 0 {
			c = f.addGrain(c, h, noise64(x, y^0x5bd1e995))
		}
		if f.vignette > 0 {
			dx := float64(x) + 0.5 - f.cx
			c = c.Scale(max(0, 1-f.vignette*(dx*dx+dy*dy)/f.r2))
		}
		// Rounding with a random threshold instead of 0.5 hides the bands
		// that a slow gradient would otherwise show.
		r := quantize(c.R, unit(h>>48))
		g := quantize(c.G, unit(h>>32))
		b := quantize(c.B, unit(h>>16))
		px := out[i*4 : i*4+4 : i*4+4]
		if order == BGRX {
			px[0], px[1], px[2], px[3] = b, g, r, 255
		} else {
			px[0], px[1], px[2], px[3] = r, g, b, 255
		}
	}
}

func (f *finish) addGrain(c hue.RGB, h, k uint64) hue.RGB {
	// The average effect of the noise shifts the colour slightly and does not
	// depend on resolution; the deviation from that average does.
	mean := func(v, tint float64) float64 {
		v += (0.5 - v) * f.grain * chroma / 2
		v += (0.5 - v) * f.grain * grey / 2
		return v + (tint-v)*f.grain*board/2
	}
	m := hue.RGB{R: mean(c.R, f.tint.R), G: mean(c.G, f.tint.G), B: mean(c.B, f.tint.B)}

	a1, a2, a3 := unit(h)*chroma, unit(k)*grey, unit(k>>16)*board
	n := unit(k >> 32)
	var even float64
	if f.pale1 > f.pale0 {
		even = smoothstep(f.pale0, f.pale1, luma(c))
	}
	full := func(v, r, tint float64) float64 {
		v += (r - v) * a1
		v += (n - v) * a2
		return v + (tint-v)*a3
	}
	mean1 := func(v, tint float64) float64 {
		v += (0.5 - v) * chroma / 2
		v += (0.5 - v) * grey / 2
		return v + (tint-v)*board/2
	}
	noisy := hue.RGB{
		R: m.R + f.dev*(full(c.R, unit(h>>16), f.tint.R)-mean1(c.R, f.tint.R)),
		G: m.G + f.dev*(full(c.G, unit(h>>32), f.tint.G)-mean1(c.G, f.tint.G)),
		B: m.B + f.dev*(full(c.B, unit(h>>48), f.tint.B)-mean1(c.B, f.tint.B)),
	}
	if even == 0 {
		return noisy
	}
	return noisy.Lerp(f.even(m, unit(k)+n-1), even)
}

// even is the grain for white stones. Noise that mixes in random greys can
// hardly make a pale colour lighter, only darker and duller, so on a dense
// screen it looks like specks of dirt. This one goes as far up as down, by the
// same amount in every channel, which keeps the dark side warm. The average
// colour is the same. t is random in (-1,1), mostly near 0.
func (f *finish) even(mean hue.RGB, t float64) hue.RGB {
	d := f.evenDev * t
	return hue.RGB{R: mean.R + d, G: mean.G + d, B: mean.B + d}
}

func luma(c hue.RGB) float64 { return 0.299*c.R + 0.587*c.G + 0.114*c.B }

func quantize(v, threshold float64) byte {
	v = v*255 + threshold
	if !(v > 0) {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(v)
}

// unit turns the low 16 bits into a number in [0,1).
func unit(h uint64) float64 { return float64(h&0xffff) / 65536 }

// noise64 hashes a pixel position (SplitMix64's finaliser).
func noise64(x, y int) uint64 {
	h := uint64(uint32(x))<<32 | uint64(uint32(y))
	h = (h ^ h>>30) * 0xbf58476d1ce4e5b9
	h = (h ^ h>>27) * 0x94d049bb133111eb
	return h ^ h>>31
}

// hash2 gives a repeatable random number in [0,1) for a lattice point.
func hash2(x, y int, seed uint32) float64 {
	h := uint32(x)*0x9E3779B1 ^ uint32(y)*0x85EBCA77 ^ seed*0xC2B2AE3D
	h = (h ^ h>>15) * 0x2C1B3C6D
	h = (h ^ h>>12) * 0x297A2D39
	return float64(h^h>>15) / (1 << 32)
}

// smoothNoise is value noise in [0,1) with features about one unit across.
func smoothNoise(x, y float64, seed uint32) float64 {
	fx, fy := math.Floor(x), math.Floor(y)
	u, v := x-fx, y-fy
	i, j := int(fx), int(fy)
	u, v = u*u*u*(u*(u*6-15)+10), v*v*v*(v*(v*6-15)+10)
	a, b := hash2(i, j, seed), hash2(i+1, j, seed)
	c, d := hash2(i, j+1, seed), hash2(i+1, j+1, seed)
	return a + (b-a)*u + (c-a+(a-b-c+d)*u)*v
}

// fbm sums octaves of noise, each twice as fine and half as strong. The result
// is centred on zero, roughly in [-1,1].
func fbm(x, y float64, octaves int, seed uint32) float64 {
	sum, amp := 0.0, 1.0
	for o := range octaves {
		sum += amp * (smoothNoise(x, y, seed+uint32(o)*101) - 0.5)
		x, y = x*2.03+17.1, y*2.03-9.7
		amp /= 2
	}
	return sum
}

func smoothstep(from, to, v float64) float64 {
	t := clamp01((v - from) / (to - from))
	return t * t * (3 - 2*t)
}

func clamp01(v float64) float64 { return max(0, min(1, v)) }

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

// Changed lists the points that look different in two positions of the same
// game, including those that gained or lost the last-move mark.
func Changed(a, b *goban.Position) [][2]int {
	var out [][2]int
	for y := range b.Size {
		for x := range b.Size {
			at := [2]int{x, y}
			if a.At(x, y) != b.At(x, y) ||
				(a.HasLast && a.Last == at) != (b.HasLast && b.Last == at) {
				out = append(out, at)
			}
		}
	}
	return out
}
