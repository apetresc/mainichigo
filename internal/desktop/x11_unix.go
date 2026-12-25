//go:build unix && !darwin

package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/randr"
	"github.com/jezek/xgb/xproto"

	"github.com/apetresc/mainichigo/internal/render"
)

// The x11 backend paints the root window, for window managers that leave it
// alone (i3, bspwm, awesome, Openbox and so on).

func init() {
	methods["x11"] = newX11
	// The library reports things that are not errors, such as the lack of an
	// authority file. Real ones come back to us from the calls themselves.
	xgb.Logger = log.New(io.Discard, "", 0)
}

type x11 struct {
	c      *xgb.Conn
	screen *xproto.ScreenInfo
	gone   chan struct{}
	gc     xproto.Gcontext

	pixmap   xproto.Pixmap
	w, h     int
	monitors []image.Rectangle
	views    []*render.Canvas
}

func newX11(o Options) (Backend, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("cannot reach the X server: %w", err)
	}
	x := &x11{c: c, screen: xproto.Setup(c).DefaultScreen(c), gone: make(chan struct{})}
	if d := x.screen.RootDepth; d != 24 && d != 32 {
		c.Close()
		return nil, fmt.Errorf("X screens with %d-bit colour are not supported", d)
	}
	// Leave the last picture up when we exit.
	xproto.SetCloseDownMode(c, xproto.CloseDownRetainPermanent)
	go func() {
		defer close(x.gone)
		for {
			if ev, err := c.WaitForEvent(); ev == nil && err == nil {
				return // the connection is closed
			}
		}
	}()
	return x, nil
}

func (x *x11) Gone() <-chan struct{} { return x.gone }

func (x *x11) Close() error {
	x.c.Close()
	<-x.gone
	return nil
}

func (x *x11) Show(_ context.Context, f render.Frame, _ time.Duration) error {
	root := xproto.Drawable(x.screen.Root)
	geo, err := xproto.GetGeometry(x.c, root).Reply()
	if err != nil {
		return err
	}
	monitors := xMonitors(x.c, x.screen.Root)
	if len(monitors) == 0 {
		monitors = []image.Rectangle{image.Rect(0, 0, int(geo.Width), int(geo.Height))}
	}
	if x.pixmap == 0 || x.w != int(geo.Width) || x.h != int(geo.Height) || !equal(monitors, x.monitors) {
		if err := x.resize(int(geo.Width), int(geo.Height), monitors); err != nil {
			return err
		}
	}
	for i, view := range x.views {
		for _, r := range view.Update(f) {
			if err := x.upload(view, r, x.monitors[i].Min); err != nil {
				return err
			}
		}
	}
	return x.publish()
}

func (x *x11) resize(w, h int, monitors []image.Rectangle) error {
	id, err := xproto.NewPixmapId(x.c)
	if err != nil {
		return err
	}
	root := xproto.Drawable(x.screen.Root)
	if err := xproto.CreatePixmapChecked(x.c, x.screen.RootDepth, id, root, uint16(w), uint16(h)).Check(); err != nil {
		return err
	}
	if x.gc == 0 {
		if x.gc, err = xproto.NewGcontextId(x.c); err != nil {
			return err
		}
		if err := xproto.CreateGCChecked(x.c, x.gc, root, xproto.GcForeground, []uint32{0}).Check(); err != nil {
			return err
		}
	}
	xproto.PolyFillRectangle(x.c, xproto.Drawable(id), x.gc, []xproto.Rectangle{{Width: uint16(w), Height: uint16(h)}})
	if x.pixmap != 0 {
		xproto.FreePixmap(x.c, x.pixmap)
	}
	x.pixmap, x.w, x.h, x.monitors, x.views = id, w, h, monitors, nil
	for _, m := range monitors {
		x.views = append(x.views, render.NewCanvas(m.Dx(), m.Dy(), render.BGRX))
	}
	return nil
}

// upload copies part of a canvas into the pixmap, in pieces small enough for
// one X request each.
func (x *x11) upload(c *render.Canvas, r image.Rectangle, at image.Point) error {
	rowBytes := r.Dx() * 4
	rows := max(1, (200<<10)/rowBytes)
	for y := r.Min.Y; y < r.Max.Y; y += rows {
		n := min(rows, r.Max.Y-y)
		data := make([]byte, 0, n*rowBytes)
		for j := y; j < y+n; j++ {
			data = append(data, c.Pix[j*c.Stride+r.Min.X*4:][:rowBytes]...)
		}
		if err := xproto.PutImageChecked(x.c, xproto.ImageFormatZPixmap, xproto.Drawable(x.pixmap), x.gc,
			uint16(r.Dx()), uint16(n), int16(at.X+r.Min.X), int16(at.Y+y), 0, x.screen.RootDepth, data).Check(); err != nil {
			return err
		}
	}
	return nil
}

// publish makes the pixmap the root background and announces it the way
// compositors and transparent terminals expect.
func (x *x11) publish() error {
	id := make([]byte, 4)
	binary.LittleEndian.PutUint32(id, uint32(x.pixmap))
	var old [2]xproto.Pixmap
	var atoms [2]xproto.Atom
	for i, name := range [2]string{"_XROOTPMAP_ID", "ESETROOT_PMAP_ID"} {
		a, err := xproto.InternAtom(x.c, false, uint16(len(name)), name).Reply()
		if err != nil {
			return err
		}
		atoms[i] = a.Atom
		if p, err := xproto.GetProperty(x.c, false, x.screen.Root, a.Atom, xproto.AtomPixmap, 0, 1).Reply(); err == nil && len(p.Value) == 4 {
			old[i] = xproto.Pixmap(binary.LittleEndian.Uint32(p.Value))
		}
	}
	// By convention a wallpaper program left over from before is dismissed by
	// killing the owner of its pixmap, if both properties name the same one.
	if old[0] != 0 && old[0] == old[1] && old[0] != x.pixmap && uint32(old[0])&^x.mask() != uint32(x.pixmap)&^x.mask() {
		xproto.KillClient(x.c, uint32(old[0]))
	}
	for _, a := range atoms {
		xproto.ChangeProperty(x.c, xproto.PropModeReplace, x.screen.Root, a, xproto.AtomPixmap, 32, 1, id)
	}
	xproto.ChangeWindowAttributes(x.c, x.screen.Root, xproto.CwBackPixmap, []uint32{uint32(x.pixmap)})
	return xproto.ClearAreaChecked(x.c, true, x.screen.Root, 0, 0, 0, 0).Check()
}

// mask covers the bits of a resource number that one client may vary.
func (x *x11) mask() uint32 { return xproto.Setup(x.c).ResourceIdMask }

func xMonitors(c *xgb.Conn, root xproto.Window) []image.Rectangle {
	if randr.Init(c) != nil {
		return nil
	}
	res, err := randr.GetScreenResourcesCurrent(c, root).Reply()
	if err != nil {
		return nil
	}
	var out []image.Rectangle
	for _, id := range res.Crtcs {
		info, err := randr.GetCrtcInfo(c, id, res.ConfigTimestamp).Reply()
		if err != nil || info.Mode == 0 || info.Width == 0 {
			continue
		}
		r := image.Rect(0, 0, int(info.Width), int(info.Height)).Add(image.Pt(int(info.X), int(info.Y)))
		mirrored := false
		for _, m := range out {
			mirrored = mirrored || r == m
		}
		if !mirrored {
			out = append(out, r)
		}
	}
	return out
}

func equal(a, b []image.Rectangle) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func xScreen() (int, int, error) {
	c, err := xgb.NewConn()
	if err != nil {
		return 0, 0, err
	}
	defer c.Close()
	s := xproto.Setup(c).DefaultScreen(c)
	w, h := 0, 0
	for _, m := range xMonitors(c, s.Root) {
		if m.Dx()*m.Dy() > w*h {
			w, h = m.Dx(), m.Dy()
		}
	}
	if w == 0 {
		w, h = int(s.WidthInPixels), int(s.HeightInPixels)
	}
	if w == 0 {
		return 0, 0, errors.New("the X server reports no screens")
	}
	return w, h, nil
}

// xDesktop returns an error unless a program, known by its window class, has
// a window that serves as the desktop.
func xDesktop(class string) error {
	c, err := xgb.NewConn()
	if err != nil {
		return fmt.Errorf("cannot reach the X server: %w", err)
	}
	defer c.Close()
	var atoms [3]xproto.Atom
	for i, name := range [3]string{"_NET_CLIENT_LIST", "_NET_WM_WINDOW_TYPE", "_NET_WM_WINDOW_TYPE_DESKTOP"} {
		a, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
		if err != nil {
			return err
		}
		atoms[i] = a.Atom
	}
	ids := func(w xproto.Window, property, kind xproto.Atom) []uint32 {
		p, err := xproto.GetProperty(c, false, w, property, kind, 0, 4096).Reply()
		if err != nil || p.Format != 32 {
			return nil // the window may just have closed
		}
		var out []uint32
		for v := p.Value; len(v) >= 4; v = v[4:] {
			out = append(out, xgb.Get32(v))
		}
		return out
	}
	for _, w := range ids(xproto.Setup(c).DefaultScreen(c).Root, atoms[0], xproto.AtomWindow) {
		w := xproto.Window(w)
		if !slices.Contains(ids(w, atoms[1], xproto.AtomAtom), uint32(atoms[2])) {
			continue
		}
		p, err := xproto.GetProperty(c, false, w, xproto.AtomWmClass, xproto.AtomString, 0, 64).Reply()
		if err == nil && slices.Contains(strings.Split(string(p.Value), "\x00"), class) {
			return nil
		}
	}
	return fmt.Errorf("%s is not showing a desktop", class)
}
