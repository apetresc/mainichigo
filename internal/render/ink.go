package render

import (
	"image"
	"math"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/hue"
	"github.com/apetresc/mainichigo/internal/sky"
)

// The ink style is brush and sumi ink on handmade paper: one side's stones are
// blots that have bled a little, the other's are single brushed circles, and
// the last move is a vermilion seal.

var ink = &Style{
	Name:    "ink",
	Summary: "Brush and ink on handmade paper. The last move is a red seal.",
	Params: common(0.80, 0.2, 0.22,
		Param{Key: "paper", Kind: Color, Default: "#ece3d0", Help: "Colour of the paper."},
		Param{Key: "ink", Kind: Color, Default: "#1d1b1e", Help: "Colour of the ink. Try pale ink on dark paper."},
		Param{Key: "seal", Kind: Color, Default: "#c8371f", Help: "Colour of the last-move mark."},
		Param{Key: "daylight", Kind: Number, Default: 0.6, Min: 0, Max: 1, Help: "How much the paper dims and warms with the light outside."},
	),
	Sky:          sky.At,
	FollowsLight: func(v Values) bool { return v.Num("daylight") > 0 },
	New:          newInk,
}

func newInk(s *Scene, v Values) *Picture {
	l := newLayout(s, v)
	paper, _ := v.Color("paper")
	inkColor, _ := v.Color("ink")
	seal, _ := v.Color("seal")
	paperL, inkL, sealL := paper.Linear(), inkColor.Linear(), seal.Linear()
	wash := s.Light.Wash(v.Num("daylight"))
	mark := v.On("mark") && s.Pos.HasLast
	aa := 1 / l.cell // one pixel in board units
	last := float64(l.n - 1)

	// The filled stones are Black's, unless the ink is the lighter of the two.
	solid, hollow := goban.Black, goban.White
	if inkL.Luma() > paperL.Luma() {
		solid, hollow = hollow, solid
	}

	return &Picture{
		Grain:    v.Num("grain"),
		Vignette: v.Num("vignette"),
		Tint:     paper,
		Row: func(dst []hue.RGB, x0, y int) {
			for i := range dst {
				// Board units, so the brushwork is the same at any size.
				bx := (float64(x0+i) + 0.5 - l.x0) / l.cell
				by := (float64(y) + 0.5 - l.y0) / l.cell

				c := paperL.Scale(washi(bx, by, aa))
				gx, gy := int(math.Floor(bx+0.5)), int(math.Floor(by+0.5))
				stone := s.Pos.At(gx, gy)

				wet, bare := 0.0, 0.0
				// Neighbours can bleed over the cell boundary.
				for j := gy - 1; j <= gy+1; j++ {
					for k := gx - 1; k <= gx+1; k++ {
						if s.Pos.At(k, j) == solid {
							dx, dy := bx-float64(k), by-float64(j)
							if r2 := dx*dx + dy*dy; r2 < 0.45 {
								wet = max(wet, blot(dx, dy, uint32(j*l.n+k), aa))
							}
						}
					}
				}
				if stone == hollow {
					var ring float64
					ring, bare = brushRing(bx-float64(gx), by-float64(gy), uint32(gy*l.n+gx), aa)
					wet = max(wet, ring)
				}

				lines := max(brushLine(bx, by, last, 1, aa), brushLine(by, bx, last, 2, aa))
				if star(l.n, gx, gy) {
					d := math.Hypot(bx-float64(gx), by-float64(gy)) - 0.075
					lines = max(lines, 0.8*clamp01(0.5-d/aa))
				}
				c = stain(c, inkL, max(wet, lines*(1-bare)))

				if mark && gx == s.Pos.Last[0] && gy == s.Pos.Last[1] {
					c = c.Lerp(sealL, 0.92*sealMark(bx-float64(gx), by-float64(gy), aa))
				}
				dst[i] = c.Mul(wash).SRGB()
			}
		},
		Dirty: func(point [2]int) image.Rectangle { return l.around(point, l.cell*0.72+1) },
	}
}

// washi is the brightness of the paper: soft mottling and long loose fibres.
func washi(x, y, aa float64) float64 {
	v := 1 + 0.045*fbm(x*0.35, y*0.35, 3, 5) + 0.03*(smoothNoise(x*7, y*7, 6)-0.5)
	// One curved fibre per cell of a coarse grid, checked from its neighbours.
	const grid = 1.7
	fx, fy := math.Floor(x/grid), math.Floor(y/grid)
	for j := -1.0; j <= 1; j++ {
		for i := -1.0; i <= 1; i++ {
			cx, cy := int(fx+i), int(fy+j)
			ox := x/grid - (fx + i + hash2(cx, cy, 21))
			oy := y/grid - (fy + j + hash2(cx, cy, 22))
			sin, cos := math.Sincos(hash2(cx, cy, 23) * math.Pi)
			along, across := ox*cos+oy*sin, -ox*sin+oy*cos
			length := 0.25 + 0.6*hash2(cx, cy, 24)
			if math.Abs(along) > length {
				continue
			}
			across += (hash2(cx, cy, 25) - 0.5) * 0.9 * along * along
			d := math.Abs(across)*grid - 0.012
			taper := 1 - math.Abs(along)/length
			tone := hash2(cx, cy, 26) - 0.62
			v += 0.11 * tone * clamp01(0.5-d/max(aa, 0.02)) * smoothstep(0, 0.4, taper)
		}
	}
	return v
}

// stain lays ink of the given density over a colour. Ink filters light rather
// than covering it, so densities multiply; this is what gives thin ink its
// clean grey and thick ink its depth.
func stain(c, ink hue.RGB, density float64) hue.RGB {
	if density <= 0 {
		return c
	}
	f := func(c, i float64) float64 { return c * math.Pow(max(i, 1e-3)/max(c, 1e-3), density) }
	return hue.RGB{R: f(c.R, ink.R), G: f(c.G, ink.G), B: f(c.B, ink.B)}
}

// blot is the density of ink in a black stone.
func blot(dx, dy float64, seed uint32, aa float64) float64 {
	ox, oy := 40*hash2(int(seed), 1, 31), 40*hash2(int(seed), 2, 31)
	r := math.Hypot(dx, dy)
	// Lopsided, with a fine feathery edge where it soaked into the paper.
	edge := 0.445 + 0.035*fbm(dx*2.2+ox, dy*2.2+oy, 2, 33) + 0.030*fbm(dx*13+ox, dy*13+oy, 2, 35)
	d := r - edge
	body := smoothstep(max(0.018, aa), -max(0.018, aa), d)
	halo := 0.16 * smoothstep(0.075, 0, d)
	// Pigment collects at the rim as it dries; the middle stays uneven.
	tone := 0.84 + 0.13*smoothstep(-0.13, -0.01, d) + 0.26*fbm(dx*3.4+oy, dy*3.4+ox, 3, 37)
	return clamp01(max(halo, body*tone))
}

// brushRing is a white stone: one turn of a loaded brush that runs dry towards
// the end. bare is where the paper shows and covers the grid lines.
func brushRing(dx, dy float64, seed uint32, aa float64) (ink, bare float64) {
	r := math.Hypot(dx, dy)
	start := hash2(int(seed), 3, 41) * 2 * math.Pi
	turn := (math.Atan2(dy, dx) - start) / (2 * math.Pi)
	turn -= math.Floor(turn)
	wobble := 0.026 * fbm(dx*2.5+float64(seed), dy*2.5, 2, 43)
	soft := max(0.016, aa)
	mid := 0.385 + wobble
	// The stroke runs a little past a full turn, so near the start there are
	// two layers: the press of the brush and the dry tail crossing it.
	const length = 1.10
	for t := turn; t < length; t++ {
		at := mid + 0.022 - 0.045*t // spirals slightly inwards
		half := 0.026 + 0.036*smoothstep(0, 0.16, t)*(1-0.62*smoothstep(0.25, length, t))
		half *= 0.82 + 0.40*smoothNoise(t*8, float64(seed), 45)
		layer := smoothstep(soft, -soft, math.Abs(r-at)-half)
		// Bristle marks open up as the ink runs out.
		dry := smoothstep(0.40, length, t)
		bristle := smoothNoise((r-at)*120, t*9+float64(seed)*3, 47)
		layer *= 1 - 0.9*dry*smoothstep(0.62-0.30*dry, 0.85-0.20*dry, bristle)
		layer *= 0.95 - 0.25*dry
		layer *= smoothstep(0, 0.02, t) * smoothstep(length, length-0.10, t)
		ink = max(ink, layer)
	}
	bare = smoothstep(max(0.02, aa), -max(0.02, aa), r-mid)
	return ink, bare
}

// brushLine is the family of thin lines at whole values of a, running along b.
func brushLine(a, b, last float64, seed uint32, aa float64) float64 {
	i := math.Floor(a + 0.5)
	if i < 0 || i > last {
		return 0
	}
	// Every line overshoots by its own small amount.
	over := 0.05 + 0.13*hash2(int(i), 1, seed+50)
	under := 0.05 + 0.13*hash2(int(i), 2, seed+50)
	if b < -under || b > last+over {
		return 0
	}
	drift := 0.020 * (smoothNoise(b*0.5, i*7, seed+60) - 0.5)
	half := 0.009 + 0.011*smoothNoise(b*0.9, i*3, seed+70)
	if i == 0 || i == last {
		half *= 1.7
	}
	d := math.Abs(a-i-drift) - half
	tone := 0.42 + 0.33*smoothNoise(b*1.7, i*5, seed+80)
	ends := smoothstep(-under, -under+0.25, b) * smoothstep(last+over, last+over-0.35, b)
	return tone * (0.45 + 0.55*ends) * clamp01(0.5-d/aa) * min(1, 2*half/aa+0.35)
}

// sealMark is a small carved seal: a square with worn edges and one cut line.
func sealMark(dx, dy, aa float64) float64 {
	worn := 0.018 * fbm(dx*19, dy*19, 2, 53)
	d := max(math.Abs(dx), math.Abs(dy)) - 0.135 + worn
	a := clamp01(0.5 - d/max(aa, 0.02))
	inner := math.Abs(max(math.Abs(dx), math.Abs(dy))-0.082) - 0.013
	return a * (1 - 0.85*clamp01(0.5-inner/max(aa, 0.015)))
}
