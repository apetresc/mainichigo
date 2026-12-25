package render

import (
	"image"
	"maps"

	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/sky"
)

// Frame is one state of the wallpaper, independent of any screen's size.
type Frame struct {
	Pos    *goban.Position
	Light  sky.Light
	Style  *Style
	Values Values
}

// Scene fits the frame to a screen.
func (f Frame) Scene(w, h int) *Scene { return &Scene{Pos: f.Pos, Light: f.Light, W: w, H: h} }

// Canvas is one screen's worth of pixels, kept so that the next frame only
// has to redraw what is different.
type Canvas struct {
	W, H   int
	Pix    []byte
	Stride int
	Order  Order

	shown *Frame
}

// NewCanvas allocates a canvas in ordinary memory.
func NewCanvas(w, h int, order Order) *Canvas {
	return &Canvas{W: w, H: h, Pix: make([]byte, w*h*4), Stride: w * 4, Order: order}
}

// Update brings the canvas to a new frame and returns the areas it redrew.
func (c *Canvas) Update(f Frame) []image.Rectangle {
	areas, p := c.plan(f)
	for _, r := range areas {
		p.Draw(f.Scene(c.W, c.H), Surface{c.Pix, c.Stride, c.Order, image.Point{}}, r)
	}
	c.shown = &f
	return areas
}

// Patch is the difference between two frames: a few rectangles of new pixels.
type Patch struct {
	Pieces []Piece
	frame  Frame
}

// Piece is one rectangle of a patch, tightly packed.
type Piece struct {
	Rect   image.Rectangle
	Pix    []byte
	Stride int
}

// Area is the number of pixels in the patch.
func (p *Patch) Area() (n int) {
	for _, q := range p.Pieces {
		n += q.Rect.Dx() * q.Rect.Dy()
	}
	return n
}

// Diff draws what is needed to reach a new frame without touching the canvas.
func (c *Canvas) Diff(f Frame) *Patch {
	areas, p := c.plan(f)
	patch := &Patch{frame: f}
	for _, r := range areas {
		q := Piece{r, make([]byte, r.Dx()*4*r.Dy()), r.Dx() * 4}
		p.Draw(f.Scene(c.W, c.H), Surface{q.Pix, q.Stride, c.Order, r.Min}, r)
		patch.Pieces = append(patch.Pieces, q)
	}
	return patch
}

// Copy returns what is on the canvas where a patch would go.
func (c *Canvas) Copy(p *Patch) []Piece {
	out := make([]Piece, len(p.Pieces))
	for i, q := range p.Pieces {
		out[i] = Piece{q.Rect, make([]byte, len(q.Pix)), q.Stride}
		for y := range q.Rect.Dy() {
			copy(out[i].Pix[y*q.Stride:][:q.Stride], c.Row(q.Rect, y))
		}
	}
	return out
}

// Row is the part of a canvas row that lies y rows into a rectangle.
func (c *Canvas) Row(r image.Rectangle, y int) []byte {
	return c.Pix[(r.Min.Y+y)*c.Stride+r.Min.X*4:][:r.Dx()*4]
}

// Apply copies a finished patch onto the canvas.
func (c *Canvas) Apply(p *Patch) {
	for _, q := range p.Pieces {
		for y := range q.Rect.Dy() {
			copy(c.Row(q.Rect, y), q.Pix[y*q.Stride:])
		}
	}
	c.shown = &p.frame
}

func (c *Canvas) plan(f Frame) ([]image.Rectangle, *Picture) {
	return Plan(c.shown, f, c.W, c.H)
}

// Plan works out which areas of a w by h screen have to be redrawn to get from
// one frame to the next, and returns the picture to draw them from. Nil for the
// old frame means that nothing is there yet.
func Plan(old *Frame, f Frame, w, h int) ([]image.Rectangle, *Picture) {
	all := image.Rect(0, 0, w, h)
	p := f.Style.New(f.Scene(w, h), f.Values)
	if old == nil || old.Style != f.Style || old.Light != f.Light ||
		old.Pos.Size != f.Pos.Size || !maps.Equal(old.Values, f.Values) {
		return []image.Rectangle{all}, p
	}
	changed := Changed(old.Pos, f.Pos)
	if len(changed) > 0 && p.Dirty == nil {
		return []image.Rectangle{all}, p
	}
	// A move usually touches two distant spots: the new stone, and the old
	// one that loses its mark. Join areas only where that saves work.
	var areas []image.Rectangle
	for _, at := range changed {
		r := p.Dirty(at).Intersect(all)
		for i := 0; i < len(areas); i++ {
			if u := r.Union(areas[i]); size(u) <= size(r)+size(areas[i]) {
				r = u
				areas = append(areas[:i], areas[i+1:]...)
				i = -1 // the bigger area may now meet others
			}
		}
		if !r.Empty() {
			areas = append(areas, r)
		}
	}
	return areas, p
}

func size(r image.Rectangle) int { return r.Dx() * r.Dy() }
