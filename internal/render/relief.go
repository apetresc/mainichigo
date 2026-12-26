package render

import (
	"math"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/hue"
	"github.com/apetresc/mainichigo/internal/sky"
)

// The relief style draws influence as terrain. Every stone pushes the ground
// up (White) or down (Black); the result is shaded by the sun and drawn as a
// contour map, with the shoreline running between the two sides.

var relief = &Style{
	Name:       "relief",
	Summary:    "The balance of power as a contour map: White raises mountains, Black digs the sea.",
	Unfinished: true,
	Params: common(1.0, 0.15, 0.30,
		Param{Key: "land", Kind: Color, Default: "#d8c9a3", Help: "Colour of White's high ground."},
		Param{Key: "sea", Kind: Color, Default: "#16384a", Help: "Colour of Black's deep water."},
		Param{Key: "contours", Kind: Number, Default: 7.0, Min: 0, Max: 20, Help: "Contour lines on each side of the shore."},
		Param{Key: "height", Kind: Number, Default: 1.0, Min: 0, Max: 3, Help: "How rugged the terrain looks."},
		Param{Key: "stones", Kind: Toggle, Default: true, Help: "Show the stones."},
		Param{Key: "daylight", Kind: Number, Default: 0.7, Min: 0, Max: 1, Help: "How much the map dims and warms with the light outside."},
	),
	Sky:          sky.At,
	FollowsLight: func(v Values) bool { return true },
	New:          newRelief,
}

func newRelief(s *Scene, v Values) *Picture {
	l := newLayout(s, v)
	land, _ := v.Color("land")
	sea, _ := v.Color("sea")
	f := newField(s.Pos)
	levels := v.Num("contours")
	rugged := v.Num("height")
	wash := s.Light.Wash(v.Num("daylight"))
	mark := v.On("mark") && s.Pos.HasLast
	stones := v.On("stones")
	sun := s.Light.Toward
	// At dusk the light has no direction, and the hills go flat until there is
	// a lamp to see them by.
	relief := 1.05 * clamp01(s.Light.Key.Luma()/0.25)
	aa := 1 / l.cell

	// Tints from the deepest water to the highest peak, precomputed because
	// perceptual blending is slow.
	shore := hue.Mix(land, sea, 0.30)
	var ramp [513]hue.RGB
	for i := range ramp {
		h := float64(i)/256 - 1
		var c hue.RGB
		if h < 0 {
			c = hue.Mix(hue.Mix(shore, sea, 0.52), sea.Scale(0.62), math.Pow(-h, 0.8))
		} else {
			c = hue.Mix(shore, hue.Mix(land, hue.RGB{R: 1, G: 1, B: 1}, 0.45), math.Pow(h, 0.9))
		}
		ramp[i] = c.Linear()
	}
	lineInk := sea.Scale(0.45).Linear()
	white := hue.Mix(land, hue.RGB{R: 1, G: 1, B: 1}, 0.75).Linear()
	black := sea.Scale(0.35).Linear()
	red := hue.MustHex("#d6452b").Linear()

	return &Picture{
		Grain:    v.Num("grain"),
		Vignette: v.Num("vignette"),
		Tint:     shore,
		Row: func(dst []hue.RGB, x0, y int) {
			for i := range dst {
				bx := (float64(x0+i) + 0.5 - l.x0) / l.cell
				by := (float64(y) + 0.5 - l.y0) / l.cell
				h, gx, gy := f.at(bx, by)
				// Fine roughness on land only, so that water looks smooth.
				rough := 0.05 * smoothstep(0, 0.3, h)
				if rough > 0 {
					h += rough * fbm(bx*1.3, by*1.3, 3, 71)
				}

				p := (max(-1, min(1, h)) + 1) * 256
				j := min(511, int(p))
				c := ramp[j].Lerp(ramp[j+1], p-float64(j))

				// Hill shading from the real direction of the light. Water is
				// flatter than land.
				k := rugged * 2.1
				if h < 0 {
					k *= 0.45
				}
				nx, ny := -gx*k, -gy*k
				n := 1 / math.Sqrt(nx*nx+ny*ny+1)
				flat := sun[2]
				shade := (nx*sun[0]+ny*sun[1]+sun[2])*n - flat
				c = c.Scale(max(0.25, 1+relief*shade))

				slope := math.Hypot(gx, gy)
				if levels > 0 && slope > 1e-5 {
					q := h * levels
					near := math.Abs(q-math.Round(q)) / levels / slope // in board units
					index := math.Round(q)
					w, a := 0.012, 0.22
					switch {
					case index == 0:
						w, a = 0.030, 0.80
					case math.Mod(index, 4) == 0:
						w, a = 0.018, 0.42
					}
					w = max(w, 0.45*aa)
					// Fade where the ground is nearly level and the line
					// would smear.
					a *= smoothstep(0.004, 0.03, slope)
					c = c.Lerp(lineInk, a*clamp01((w-near)/aa+0.5))
				}

				if stones {
					ix, iy := int(math.Floor(bx+0.5)), int(math.Floor(by+0.5))
					if st := s.Pos.At(ix, iy); st != goban.Empty {
						d := math.Hypot(bx-float64(ix), by-float64(iy))
						fill, rim := white, black
						if st == goban.Black {
							fill, rim = black, white
						}
						c = c.Lerp(rim, 0.55*clamp01((0.235-d)/aa+0.5))
						c = c.Lerp(fill, clamp01((0.205-d)/aa+0.5))
						if mark && ix == s.Pos.Last[0] && iy == s.Pos.Last[1] {
							c = c.Lerp(red, clamp01((0.095-d)/aa+0.5))
							c = c.Lerp(red, clamp01((0.028-math.Abs(d-0.36))/aa+0.5))
						}
					}
				}
				dst[i] = c.Mul(wash).SRGB()
			}
		},
	}
}

// field is a smooth height map sampled on a grid finer than the board and
// interpolated with a cubic B-spline, whose gradient is continuous.
type field struct {
	n    int
	h    []float64
	off  float64
	step float64
}

const (
	fieldStep = 0.25 // samples per board unit, inverted
	fieldPad  = 9.0  // board units sampled beyond the outermost lines
)

func newField(p *goban.Position) *field {
	n := int((float64(p.Size-1)+2*fieldPad)/fieldStep) + 1
	f := &field{n: n, h: make([]float64, n*n), off: fieldPad, step: fieldStep}

	// Gaussians are separable, so a wide and a narrow bump per stone cost
	// little: blur the stones along x, then along y.
	for _, k := range []struct{ sigma, weight float64 }{{2.3, 1.05}, {0.95, 0.75}} {
		kernel := make([][]float64, p.Size) // kernel[stone][sample]
		for i := range kernel {
			kernel[i] = make([]float64, n)
			for a := range kernel[i] {
				d := float64(a)*fieldStep - fieldPad - float64(i)
				kernel[i][a] = math.Exp(-d * d / (2 * k.sigma * k.sigma))
			}
		}
		mid := make([]float64, p.Size*n) // rows of the board, blurred along x
		for y := range p.Size {
			for x := range p.Size {
				c := -float64(p.At(x, y)) // White is up
				if c == 0 {
					continue
				}
				for a, w := range kernel[x] {
					mid[y*n+a] += c * w
				}
			}
		}
		for b := range n {
			for y := range p.Size {
				w := kernel[y][b] * k.weight
				for a := range n {
					f.h[b*n+a] += w * mid[y*n+a]
				}
			}
		}
	}
	// Beyond the edge of the board lies open sea; without it the map would be
	// decided out there by vanishingly small differences. Then squash into
	// (-1,1), so that a crowded corner does not tower over the rest.
	last := float64(p.Size - 1)
	for b := range n {
		y := float64(b)*fieldStep - fieldPad
		for a := range n {
			x := float64(a)*fieldStep - fieldPad
			out := math.Hypot(max(0, -x, x-last), max(0, -y, y-last))
			f.h[b*n+a] = math.Tanh(f.h[b*n+a]*0.62 - 0.45*smoothstep(0.8, 6.5, out))
		}
	}
	return f
}

// at returns the height and its gradient per board unit.
func (f *field) at(x, y float64) (h, dx, dy float64) {
	u, v := (x+f.off)/f.step, (y+f.off)/f.step
	u, v = max(1, min(float64(f.n-3), u)), max(1, min(float64(f.n-3), v))
	iu, iv := int(u), int(v)
	wx, gx := spline(u - float64(iu))
	wy, gy := spline(v - float64(iv))
	for j := range 4 {
		row := f.h[(iv+j-1)*f.n+iu-1:]
		r := wx[0]*row[0] + wx[1]*row[1] + wx[2]*row[2] + wx[3]*row[3]
		g := gx[0]*row[0] + gx[1]*row[1] + gx[2]*row[2] + gx[3]*row[3]
		h += wy[j] * r
		dx += wy[j] * g
		dy += gy[j] * r
	}
	return h, dx / f.step, dy / f.step
}

// spline returns the cubic B-spline weights and their derivatives.
func spline(t float64) (w, g [4]float64) {
	s := 1 - t
	w = [4]float64{s * s * s / 6, (3*t*t*t - 6*t*t + 4) / 6, (3*s*s*s - 6*s*s + 4) / 6, t * t * t / 6}
	g = [4]float64{-s * s / 2, (3*t*t - 4*t) / 2, -(3*s*s - 4*s) / 2, t * t / 2}
	return
}
