package render

// The classic style is a port of a Processing sketch by kqr, by way of
// pymainichigo. The original carries this notice:
//
// Copyright (c) 2012, kqr
// All rights reserved.
//
// Redistribution and use in source and binary forms, with or without
// modification, are permitted provided that the following conditions are met:
//     * Redistributions of source code must retain the above copyright
//       notice, this list of conditions and the following disclaimer.
//     * Redistributions in binary form must reproduce the above copyright
//       notice, this list of conditions and the following disclaimer in the
//       documentation and/or other materials provided with the distribution.
//     * The names of the authors must not be used to endorse or promote
//       products derived from this software without specific prior written
//       permission.
//
// THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS" AND
// ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
// WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
// DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDERS BE LIABLE FOR ANY
// DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES
// (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES;
// LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND
// ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
// (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
// SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

import (
	"image"
	"math"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/hue"
	"github.com/apetresc/mainichigo/internal/sky"
)

var classic = &Style{
	Name:    "classic",
	Summary: "Flat stones on a grainy, vignetted field of a single colour. The original look.",
	Params: common(19.0/30, 1, 1,
		Param{Key: "color", Kind: Color, Default: "#826904", Help: "Board colour. The stones and lines are derived from it."},
		Param{Key: "night_color", Kind: Color, Default: "", Help: "If set, the board drifts to this colour around sunset and back around sunrise."},
		Param{Key: "shadow", Kind: Number, Default: 0.0, Min: 0, Max: 1, Help: "Soft shadows that go round with the sun, once a day."},
	),
	Sky: sky.Dial,
	FollowsLight: func(v Values) bool {
		return v.Str("night_color") != "" || v.Num("shadow") > 0
	},
	New: newClassic,
}

func newClassic(s *Scene, v Values) *Picture {
	l := newLayout(s, v)
	ground, _ := v.Color("color")
	if night, ok := v.Color("night_color"); ok {
		// Gold to blue goes by way of ember and plum, like the sky.
		ground = hue.Turn(night, ground, hue.MustHex("#a03030"), s.Light.Day)
	}
	h, sat, bri := ground.HSB()
	white := hue.FromHSB(h, sat/2, bri*3)
	black := hue.FromHSB(h, sat, bri/2)

	// Each line runs right across the screen at its own faint opacity.
	width := max(1, math.Round(s.Scale()))
	lines := func(length int, first float64, seed uint32) []float64 {
		a := make([]float64, length)
		for i := range l.n {
			opacity := (12 + 20*hash2(i, 0, seed)) / 255
			from := int(math.Floor(first + float64(i)*l.cell - width/2))
			for p := max(0, from); p < min(length, from+int(width)); p++ {
				a[p] = opacity
			}
		}
		return a
	}
	cols, rows := lines(s.W, l.x0, 1), lines(s.H, l.y0, 2)

	radius := l.cell / 2
	// cover is how much of a pixel a stone covers, given the way there from
	// the stone's centre.
	cover := func(dx, dy float64) float64 { return clamp01(radius - math.Hypot(dx, dy) + 0.5) }
	color := func(stone goban.Color) hue.RGB {
		if stone == goban.White {
			return white
		}
		return black
	}
	mark := v.On("mark") && s.Pos.HasLast
	markX, markY := l.point(s.Pos.Last[0], s.Pos.Last[1])
	markColor := black
	if mark && s.Pos.At(s.Pos.Last[0], s.Pos.Last[1]) == goban.Black {
		markColor = white
	}

	shadow := v.Num("shadow")
	castX, castY := castShadow(s.Light.Toward, 0.42*l.cell)
	blur := 0.16*l.cell + 0.35*math.Hypot(castX, castY)
	shade := shadow * (0.5 + 0.25*s.Light.Day)

	return &Picture{
		Grain:    v.Num("grain"),
		Vignette: v.Num("vignette"),
		Tint:     ground,
		Pale:     white,
		Row: func(dst []hue.RGB, x0, y int) {
			py := float64(y) + 0.5
			base := ground.Lerp(white, 0)
			for i := range dst {
				x := x0 + i
				px := float64(x) + 0.5
				c := base.Lerp(white, cols[x]).Lerp(white, rows[y])

				gx, gy := l.nearest(px, py)
				if shade > 0 {
					lit := 1.0
					sx, sy := l.nearest(px-castX, py-castY)
					for j := sy - 1; j <= sy+1; j++ {
						for k := sx - 1; k <= sx+1; k++ {
							if s.Pos.At(k, j) == goban.Empty {
								continue
							}
							cx, cy := l.point(k, j)
							d := math.Hypot(px-castX-cx, py-castY-cy) - radius
							lit = min(lit, smoothstep(-blur, blur, d))
						}
					}
					c = c.Scale(1 - shade*(1-lit))
				}
				cx, cy := l.point(gx, gy)
				dx, dy := px-cx, py-cy
				stone := s.Pos.At(gx, gy)
				paint, covered := black, 0.0
				if stone != goban.Empty {
					paint, covered = color(stone), cover(dx, dy)
				}
				// Where two stones touch, the seam can run through the middle
				// of a pixel. Each covers part of it, and leaving one out
				// would draw a line of board between them. Together they
				// never cover more than the whole pixel.
				if max(math.Abs(dx), math.Abs(dy)) > radius-1 {
					nx, ny := gx, gy
					if math.Abs(dx) > math.Abs(dy) {
						nx += int(math.Copysign(1, dx))
					} else {
						ny += int(math.Copysign(1, dy))
					}
					if next := s.Pos.At(nx, ny); next != goban.Empty {
						cx, cy := l.point(nx, ny)
						if part := cover(px-cx, py-cy); part > 0 {
							covered += part
							paint = paint.Lerp(color(next), part/covered)
						}
					}
				}
				c = c.Lerp(paint, covered)
				if stone != goban.Empty {
					if mark && gx == s.Pos.Last[0] && gy == s.Pos.Last[1] {
						c = c.Lerp(markColor, cross(px-markX, py-markY, l.cell/5, width))
					}
				}
				dst[i] = c
			}
		},
		Dirty: func(point [2]int) image.Rectangle {
			reach := radius + 1
			if shade > 0 {
				reach += math.Hypot(castX, castY) + blur
			}
			return l.around(point, reach)
		},
	}
}

// castShadow is how far a shadow falls from something h above the board.
func castShadow(toward [3]float64, h float64) (dx, dy float64) {
	return -toward[0] / toward[2] * h, -toward[1] / toward[2] * h
}

// around is the smallest rectangle covering everything within reach pixels of
// a point.
func (l layout) around(p [2]int, reach float64) image.Rectangle {
	x, y := l.point(p[0], p[1])
	return image.Rect(
		int(math.Floor(x-reach)), int(math.Floor(y-reach)),
		int(math.Ceil(x+reach)), int(math.Ceil(y+reach)))
}

// cross is the coverage of an X whose arms reach (arm, arm) from the centre.
func cross(dx, dy, arm, width float64) float64 {
	const s = math.Sqrt2 / 2
	u, w := math.Abs((dx+dy)*s), math.Abs((dx-dy)*s)
	along, across := max(u, w), min(u, w)
	end := clamp01(arm*math.Sqrt2 + 0.5 - along)
	return clamp01(width/2+0.5-across) * end
}
