package render

import (
	"image"
	"math"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/hue"
	"github.com/apetresc/mainichigo/internal/sky"
)

// The kaya style is a small ray tracer: a wooden board and lens-shaped stones
// under one moving light, seen by a camera that can tilt.
//
// Board space has one unit between neighbouring lines, x to the right, y
// towards the player and z up, with the playing surface at z = 0.

var kaya = &Style{
	Name:    "kaya",
	Summary: "Slate and shell on a wooden board, lit by the sun as it crosses your sky.",
	Params: common(1.04, 0.25, 0.35,
		Param{Key: "tilt", Kind: Number, Default: 38.0, Min: 0, Max: 65, Help: "Camera angle in degrees. 0 looks straight down."},
		Param{Key: "wood", Kind: Color, Default: "#d9a856", Help: "Colour of the board."},
		Param{Key: "floor", Kind: Color, Default: "#3a3029", Help: "Colour of whatever the board is standing on."},
		Param{Key: "light", Kind: Choice, Default: "leaves", Choices: []string{"plain", "window", "leaves"}, Help: "What the sunlight comes through: nothing, a paned window, or trees."},
	),
	Sky:          sky.At,
	FollowsLight: func(Values) bool { return true },
	New:          newKaya,
}

type vec struct{ x, y, z float64 }

func (a vec) add(b vec) vec              { return vec{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a vec) sub(b vec) vec              { return vec{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a vec) mul(k float64) vec          { return vec{a.x * k, a.y * k, a.z * k} }
func (a vec) dot(b vec) float64          { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a vec) unit() vec                  { return a.mul(1 / math.Sqrt(a.dot(a))) }
func (a vec) along(d vec, t float64) vec { return a.add(d.mul(t)) }

// Stones are ellipsoids. Real ones are 22 mm across and about 10 mm thick on a
// 23 mm grid.
const (
	stoneR = 0.482
	stoneH = 0.205 // half the thickness
	stoneQ = stoneR / stoneH
	margin = 0.72 // wood beyond the outermost lines
	depth  = 2.6  // thickness of the board
)

type kayaScene struct {
	pos   *goban.Position
	light sky.Light
	n     int
	mid   float64 // index of the centre of the board
	half  float64 // half the width of the board

	cam              vec
	right, down, fwd vec
	focal            float64 // pixels per unit at unit distance
	cx, cy           float64

	sun     vec
	perSide vec // horizontal drift of a sun ray per unit of height
	wood    hue.RGB
	floor   hue.RGB
	through string
	mark    bool
}

func newKaya(s *Scene, v Values) *Picture {
	n := s.Pos.Size
	k := &kayaScene{
		pos: s.Pos, light: s.Light, n: n,
		mid:     float64(n-1) / 2,
		half:    float64(n-1)/2 + margin,
		sun:     vec{s.Light.Toward[0], s.Light.Toward[1], s.Light.Toward[2]},
		through: v.Str("light"),
		mark:    v.On("mark") && s.Pos.HasLast,
	}
	wood, _ := v.Color("wood")
	floor, _ := v.Color("floor")
	k.wood, k.floor = wood.Linear(), floor.Linear()

	tilt := v.Num("tilt") * math.Pi / 180
	sin, cos := math.Sincos(tilt)
	dist := 2.4 * (2 * k.half)
	k.cam = vec{0, sin * dist, cos * dist}
	k.fwd = vec{0, -sin, -cos}
	k.right = vec{1, 0, 0}
	k.down = vec{0, cos, -sin}
	k.focal = v.Num("size") * float64(min(s.W, s.H)) / (2 * k.half) * dist
	k.cx = float64(s.W) * (0.5 + v.Num("x"))
	k.cy = float64(s.H) * (0.5 + v.Num("y"))
	// Perspective shrinks the far half of the board, and the front face hangs
	// below the near edge. Centre what shows, not the middle of the wood.
	_, far := k.project(vec{0, -k.half, 0})
	_, near := k.project(vec{0, k.half, 0})
	_, foot := k.project(vec{0, k.half, -depth})
	k.cy += k.cy - (far+max(near, foot))/2

	return &Picture{
		Grain:    v.Num("grain"),
		Vignette: v.Num("vignette"),
		Tint:     hue.RGB{R: 0.5, G: 0.5, B: 0.5},
		Row: func(dst []hue.RGB, x0, y int) {
			for i := range dst {
				px, py := float64(x0+i)+0.5, float64(y)+0.5
				c, edge := k.trace(k.ray(px, py))
				if edge { // near an outline: average a rotated grid of samples
					c = hue.RGB{}
					for _, o := range subpixels {
						s, _ := k.trace(k.ray(px+o[0], py+o[1]))
						c = c.Add(filmic(s))
					}
					dst[i] = c.Scale(1.0 / float64(len(subpixels))).SRGB()
					continue
				}
				dst[i] = filmic(c).SRGB()
			}
		},
		Dirty: k.dirty,
	}
}

var subpixels = func() (o [8][2]float64) {
	for i := range o { // an 8-rook pattern
		o[i] = [2]float64{(float64(i)+0.5)/8 - 0.5, (float64(i*3%8)+0.5)/8 - 0.5}
	}
	return
}()

// filmic rolls highlights off instead of clipping them.
func filmic(c hue.RGB) hue.RGB {
	f := func(v float64) float64 {
		v *= 1.05
		if v < 0.6 {
			return v
		}
		return 0.6 + 0.4*(1-math.Exp(-(v-0.6)/0.4))
	}
	return hue.RGB{R: f(c.R), G: f(c.G), B: f(c.B)}
}

// ray returns the direction through a pixel.
func (k *kayaScene) ray(px, py float64) vec {
	return k.fwd.add(k.right.mul((px - k.cx) / k.focal)).add(k.down.mul((py - k.cy) / k.focal)).unit()
}

// project is the inverse of ray.
func (k *kayaScene) project(p vec) (px, py float64) {
	d := p.sub(k.cam)
	z := d.dot(k.fwd)
	return k.cx + d.dot(k.right)/z*k.focal, k.cy + d.dot(k.down)/z*k.focal
}

func (k *kayaScene) centre(i, j int) vec {
	return vec{float64(i) - k.mid, float64(j) - k.mid, stoneH}
}

// hitStone intersects a ray with one stone. miss is how far the ray passes
// outside the stone relative to its radius; near zero is the outline.
func hitStone(o, d, c vec) (t, miss float64) {
	// Stretch z until the stone is a sphere.
	oc := o.sub(c)
	oc.z *= stoneQ
	e := vec{d.x, d.y, d.z * stoneQ}
	a := e.dot(e)
	b := oc.dot(e) / a
	q := oc.sub(e.mul(b))
	miss = math.Sqrt(q.dot(q))/stoneR - 1
	if miss >= 0 {
		return 0, miss
	}
	return -b - math.Sqrt((stoneR*stoneR-q.dot(q))/a), miss
}

// trace finds what a camera ray hits and shades it. The result is linear.
// edge asks for the pixel to be supersampled.
func (k *kayaScene) trace(d vec) (c hue.RGB, edge bool) {
	o := k.cam
	pixel := 1 / k.focal // width of a pixel at unit distance

	// The ray crosses the layer that holds the stones between these points.
	const top = 2 * stoneH
	hi, lo := o.along(d, (top-o.z)/d.z), o.along(d, -o.z/d.z)
	t0 := -o.z / d.z
	best, bi, bj := math.Inf(1), 0, 0
	x0, x1 := int(math.Floor(min(hi.x, lo.x)+k.mid)), int(math.Ceil(max(hi.x, lo.x)+k.mid))
	y0, y1 := int(math.Floor(min(hi.y, lo.y)+k.mid)), int(math.Ceil(max(hi.y, lo.y)+k.mid))
	for j := max(0, y0); j <= min(k.n-1, y1); j++ {
		for i := max(0, x0); i <= min(k.n-1, x1); i++ {
			if k.pos.At(i, j) == goban.Empty {
				continue
			}
			t, miss := hitStone(o, d, k.centre(i, j))
			if math.Abs(miss)*stoneR < 1.2*pixel*t0 {
				edge = true
			}
			if miss < 0 && t < best {
				best, bi, bj = t, i, j
			}
		}
	}
	if !math.IsInf(best, 1) {
		return k.stone(o.along(d, best), d, bi, bj), edge
	}

	foot := pixel * t0 // size of a pixel on the board
	if math.Abs(lo.x) < k.half && math.Abs(lo.y) < k.half {
		near := min(k.half-math.Abs(lo.x), k.half-math.Abs(lo.y))
		return k.top(lo, d, foot), edge || near < 1.5*foot
	}
	// Past the edge: the front face of the board, or the floor.
	if d.y < 0 {
		if t := (k.half - o.y) / d.y; t > 0 {
			p := o.along(d, t)
			if p.z < 0 && p.z > -depth && math.Abs(p.x) < k.half {
				return k.front(p), k.half-math.Abs(p.x) < 1.5*foot || p.z > -1.5*foot || p.z < -depth+1.5*foot
			}
		}
	}
	return k.ground(o.along(d, (-depth-o.z)/d.z)), false
}

// sunlight is how much of the sun reaches a point: 1 is all of it. skip names
// the stone the point is on.
func (k *kayaScene) sunlight(p vec, si, sj int) float64 {
	lit := 1.0
	// Follow the ray up until it clears the tallest stone.
	run := max(0, 2*stoneH-p.z) / k.sun.z
	end := p.along(k.sun, run)
	x0, x1 := int(math.Floor(min(p.x, end.x)+k.mid)), int(math.Ceil(max(p.x, end.x)+k.mid))
	y0, y1 := int(math.Floor(min(p.y, end.y)+k.mid)), int(math.Ceil(max(p.y, end.y)+k.mid))
	l := vec{k.sun.x, k.sun.y, k.sun.z * stoneQ}
	ln := math.Sqrt(l.dot(l))
	l = l.mul(1 / ln)
	for j := max(0, y0); j <= min(k.n-1, y1); j++ {
		for i := max(0, x0); i <= min(k.n-1, x1); i++ {
			if (i == si && j == sj) || k.pos.At(i, j) == goban.Empty {
				continue
			}
			oc := k.centre(i, j).sub(p)
			oc.z *= stoneQ
			b := oc.dot(l)
			if b <= 0 {
				continue
			}
			miss := math.Sqrt(max(0, oc.dot(oc)-b*b)) - stoneR
			// The sun through a window is a broad source: shadows are crisp
			// where a stone touches the board and soft further out.
			blur := 0.015 + 0.13*b
			lit = min(lit, smoothstep(-blur, blur, miss))
			if lit == 0 {
				return 0
			}
		}
	}
	return lit * k.gobo(p)
}

// gobo is the pattern of whatever the sunlight passed through on its way in.
func (k *kayaScene) gobo(p vec) float64 {
	if k.through == "plain" || k.light.Lamp {
		return 1
	}
	// Slide along the light to the board, then measure across and along the
	// direction it came from.
	x, y := p.x-k.sun.x/k.sun.z*p.z, p.y-k.sun.y/k.sun.z*p.z
	h := math.Hypot(k.sun.x, k.sun.y)
	ax, ay := 0.0, -1.0
	if h > 1e-6 {
		ax, ay = k.sun.x/h, k.sun.y/h
	}
	u, w := -x*ay+y*ax, (x*ax+y*ay)*k.sun.z
	size := 2 * k.half
	switch k.through {
	case "window":
		pane := size * 0.27
		a, b := u/pane+0.5, w/(pane*1.25)+0.32
		bar := func(v float64) float64 {
			f := math.Abs(v - math.Floor(v) - 0.5)
			return 1 - smoothstep(0.40, 0.49, f)
		}
		inside := smoothstep(-1.55, -1.45, a) * smoothstep(2.55, 2.45, a) * smoothstep(-1.06, -0.96, b) * smoothstep(2.06, 1.96, b)
		return 0.10 + 0.90*bar(a)*bar(b)*inside
	default: // leaves
		return 0.16 + 0.84*k.dapple(u/size*17, w/size*17)
	}
}

// dapple is sunlight through a tree. Every gap between leaves throws a round,
// blurred image of the sun, so the light on the ground is overlapping discs.
func (k *kayaScene) dapple(x, y float64) float64 {
	// Where the canopy is thin there are more and larger gaps.
	thin := smoothstep(-0.42, 0.40, fbm(x*0.21, y*0.21, 2, 41))
	dark := 1.0
	for layer := range 2 {
		f := 1 + 0.9*float64(layer)
		px, py := x*f+31*float64(layer), y*f
		cx, cy := math.Floor(px), math.Floor(py)
		for j := -1.0; j <= 1; j++ {
			for i := -1.0; i <= 1; i++ {
				gx, gy := int(cx+i), int(cy+j)
				seed := uint32(60 + layer)
				dx := cx + i + hash2(gx, gy, seed) - px
				dy := cy + j + hash2(gx, gy, seed+10) - py
				size := hash2(gx, gy, seed+20)
				r := (0.24 + 0.66*size*size) * (0.25 + 0.95*thin)
				d := math.Sqrt(dx*dx+dy*dy) - r
				dark *= 1 - 0.85*smoothstep(0.30, -0.30, d)
			}
		}
	}
	return 1 - dark
}

// contact is how much of the surrounding light the stones block at a point on
// the board.
func (k *kayaScene) contact(p vec) float64 {
	open := 1.0
	ci, cj := int(math.Floor(p.x+k.mid+0.5)), int(math.Floor(p.y+k.mid+0.5))
	for j := cj - 1; j <= cj+1; j++ {
		for i := ci - 1; i <= ci+1; i++ {
			if k.pos.At(i, j) == goban.Empty {
				continue
			}
			c := k.centre(i, j).sub(p)
			r2 := c.x*c.x + c.y*c.y
			gap := math.Sqrt(r2) - stoneR*0.8
			open *= 1 - 0.62*math.Exp(-max(0, gap)*max(0, gap)*22)*0.8
		}
	}
	return open
}

func (k *kayaScene) lit(albedo hue.RGB, n vec, sun, open float64) hue.RGB {
	key := k.light.Key.Scale(max(0, n.dot(k.sun)) * sun)
	return albedo.Mul(key.Add(k.light.Fill.Scale(open * (0.62 + 0.38*n.z))))
}

// top shades the playing surface.
func (k *kayaScene) top(p, d vec, foot float64) hue.RGB {
	c := k.grain(p.x, p.y, foot)
	up := vec{0, 0, 1}

	// Lacquer lines, a little uneven as if drawn with a sword's edge.
	ink := 0.0
	fx, fy := p.x+k.mid, p.y+k.mid
	i, j := math.Floor(fx+0.5), math.Floor(fy+0.5)
	last := float64(k.n - 1)
	w := 0.021
	stroke := func(across, along float64) float64 {
		if across < -0.5*w || along < -w || along > last+w {
			return 0
		}
		return 1
	}
	cover := func(dist, half, foot float64) float64 {
		// Lines thinner than a pixel fade instead of breaking up.
		return clamp01((half-dist)/foot+0.5) * min(1, 2*half/foot)
	}
	slant := max(0.25, -d.z) // pixels are longer on a tilted board
	if i >= 0 && i <= last {
		ink = max(ink, cover(math.Abs(fx-i), w, foot)*stroke(w, fy))
	}
	if j >= 0 && j <= last {
		ink = max(ink, cover(math.Abs(fy-j), w, foot/slant)*stroke(w, fx))
	}
	if star(k.n, int(i), int(j)) {
		ink = max(ink, cover(math.Hypot(fx-i, fy-j), 0.095, foot/math.Sqrt(slant)))
	}
	c = c.Lerp(hue.RGB{R: 0.018, G: 0.013, B: 0.010}, ink*0.88)

	// A rounded edge catches the light.
	near := min(k.half-math.Abs(p.x), k.half-math.Abs(p.y))
	c = c.Scale(1 + 0.25*smoothstep(0.10, 0.02, near))

	sun := k.sunlight(p, -1, -1)
	out := k.lit(c, up, sun, k.contact(p))
	// The polish shows as a faint sheen towards the light.
	half := k.sun.sub(d).unit()
	sheen := math.Pow(max(0, half.z), 60) * 0.05
	return out.Add(k.light.Key.Scale(sheen * sun))
}

// grain is the colour of the wood: straight growth rings seen edge-on, with
// pores and slow variations in tone.
func (k *kayaScene) grain(x, y, foot float64) hue.RGB {
	// A gentle bow keeps the rings from looking ruled.
	bow := 0.55*fbm(x*0.045+3, y*0.10, 2, 11) + 0.0035*(x-3)*(x-3)
	r := (y + bow*2.2) * 3.7
	r += 0.9 * (smoothNoise(3.7, r*0.35, 13) - 0.5)
	ring := r - math.Floor(r)
	// Each ring darkens slowly and ends in a sharp line.
	late := ring * ring * ring
	late *= 1 - smoothstep(0.93, 1, ring)
	id := hash2(int(math.Floor(r)), 5, 17)
	late *= 0.45 + 0.85*id

	fade := func(size float64) float64 { return smoothstep(1.2, 0.3, foot/size) }
	late *= fade(0.25)
	tone := 0.16 * fbm(x*0.13, y*0.33, 3, 23)
	fibre := (smoothNoise(x*2.3, y*46, 31) - 0.5) * 0.11 * fade(0.022)
	fibre += (smoothNoise(x*1.1, y*19, 37) - 0.5) * 0.10 * fade(0.05)
	v := 1 + tone + fibre - 0.19*late
	c := k.wood.Scale(v)
	// Darker wood is also redder.
	warm := 0.32*late - 0.35*tone
	return hue.RGB{R: c.R * (1 + 0.10*warm), G: c.G * (1 - 0.18*warm), B: c.B * (1 - 0.55*warm)}
}

func (k *kayaScene) front(p vec) hue.RGB {
	c := k.grain(p.x, p.z*0.9+31, 0.05).Scale(0.86)
	n := vec{0, 1, 0}
	edge := smoothstep(0.10, 0.02, -p.z)
	open := 0.55 + 0.3*smoothstep(-depth, 0, p.z)
	return k.lit(c, n, 0.9, open).Add(c.Mul(k.light.Key).Scale(0.18 * edge))
}

func (k *kayaScene) ground(p vec) hue.RGB {
	// Distance to the board's footprint, for its shadow and the dimness
	// around its base.
	rect := func(x, y float64) float64 {
		dx, dy := math.Abs(x)-k.half, math.Abs(y)-k.half
		return math.Hypot(max(0, dx), max(0, dy)) + min(0, max(dx, dy))
	}
	c := k.floor.Scale(1 + 0.10*fbm(p.x*0.9, p.y*9, 3, 91) + 0.06*fbm(p.x*0.12, p.y*0.12, 2, 93))
	// Follow the ray to the sun up the side of the board. The further it goes
	// before clearing the board, the softer the edge of the shadow.
	sun := 1.0
	for i := range 12 {
		f := (float64(i) + 0.5) / 12 * depth
		blur := 0.06 + 0.22*f/k.sun.z
		sun = min(sun, smoothstep(-blur, blur, rect(p.x+k.sun.x/k.sun.z*f, p.y+k.sun.y/k.sun.z*f)))
	}
	open := 0.35 + 0.65*smoothstep(-0.2, 3.5, rect(p.x, p.y))
	return k.lit(c, vec{0, 0, 1}, sun*k.gobo(vec{p.x, p.y, -depth}), open)
}

// stone shades a point on a stone.
func (k *kayaScene) stone(p, d vec, i, j int) hue.RGB {
	c := k.centre(i, j)
	q := p.sub(c)
	n := vec{q.x, q.y, q.z * stoneQ * stoneQ}.unit()
	seed := uint32(j*k.n + i)
	turn := hash2(i, j, 7) * math.Pi
	sin, cos := math.Sincos(turn)

	white := k.pos.At(i, j) == goban.White
	var albedo hue.RGB
	var gloss, tight float64
	if white {
		// Clam shell: warm white with faint growth lines.
		a, b := q.x*cos+q.y*sin, -q.x*sin+q.y*cos
		s := (a + 0.35*b*b) * (15 + 7*hash2(i, j, 9))
		line := smoothNoise(s, 0.5, seed) - 0.5
		tone := 1 - 0.05*hash2(i, j, 3) + 0.075*line
		albedo = hue.RGB{R: 0.90 * tone, G: 0.875 * tone, B: 0.82 * tone}
		gloss, tight = 0.32, 260
	} else {
		speck := 1 + 0.35*(smoothNoise(q.x*70, q.y*70, seed)-0.5)
		albedo = hue.RGB{R: 0.0205, G: 0.0215, B: 0.0235}.Scale(speck)
		gloss, tight = 0.10, 34
	}

	sun := k.sunlight(p, i, j)
	// Undersides face the board, not the room.
	open := 0.45 + 0.55*smoothstep(-0.4, 0.8, n.z)
	out := k.lit(albedo, n, sun, open)
	// Light bouncing off the wood warms the lower rim.
	bounce := k.wood.Mul(k.light.Key.Scale(0.30 * k.sun.z).Add(k.light.Fill.Scale(0.5)))
	out = out.Add(albedo.Mul(bounce).Scale(0.55 * (1 - smoothstep(-0.2, 0.7, n.z))))
	if white {
		// Shell passes a little light, so its shaded side glows.
		out = out.Add(albedo.Mul(k.light.Key).Scale(0.09 * max(0, 0.35-n.dot(k.sun)) * sun))
	}

	// Highlights: the light itself, and a Fresnel sheen of the room.
	half := k.sun.sub(d).unit()
	spec := math.Pow(max(0, n.dot(half)), tight) * gloss * 1.6
	facing := max(0, -n.dot(d))
	f := 0.035 + 0.55*math.Pow(1-facing, 5)
	out = out.Add(k.light.Key.Scale(spec * max(0.12, sun)))
	return out.Add(k.light.Fill.Scale(f * open * 0.8)).Add(k.mark1(p, i, j, white))
}

// mark1 tints a small dot on the last stone.
func (k *kayaScene) mark1(p vec, i, j int, white bool) hue.RGB {
	if !k.mark || k.pos.Last != [2]int{i, j} {
		return hue.RGB{}
	}
	c := k.centre(i, j)
	r := math.Hypot(p.x-c.x, p.y-c.y)
	a := smoothstep(0.125, 0.100, r)
	light := k.light.Key.Scale(0.7).Add(k.light.Fill)
	if white {
		return light.Mul(hue.RGB{R: -0.12, G: -0.62, B: -0.62}).Scale(a)
	}
	return light.Mul(hue.RGB{R: 0.52, G: 0.055, B: 0.035}).Scale(a)
}

// star reports whether a point carries a dot on the usual board sizes.
func star(n, x, y int) bool {
	if n < 9 || n%2 == 0 {
		return false
	}
	e := 3
	if n < 13 {
		e = 2
	}
	mid := (n - 1) / 2
	on := func(v int) bool { return v == e || v == n-1-e || v == mid }
	if !on(x) || !on(y) {
		return false
	}
	return n >= 15 || (x == mid) == (y == mid)
}

func (k *kayaScene) dirty(point [2]int) image.Rectangle {
	// A stone's shadow falls away from the sun, no further than this.
	reach := 2 * stoneH / k.sun.z
	c := k.centre(point[0], point[1])
	const pad = 1.15
	x0, x1 := c.x-pad+min(0, -k.sun.x*reach), c.x+pad+max(0, -k.sun.x*reach)
	y0, y1 := c.y-pad+min(0, -k.sun.y*reach), c.y+pad+max(0, -k.sun.y*reach)
	var r image.Rectangle
	for _, z := range [2]float64{0, 2 * stoneH} {
		for _, q := range [4]vec{{x0, y0, z}, {x1, y0, z}, {x0, y1, z}, {x1, y1, z}} {
			px, py := k.project(q)
			r = r.Union(image.Rect(int(px)-2, int(py)-2, int(px)+3, int(py)+3))
		}
	}
	return r
}
