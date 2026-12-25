//go:build unix && !darwin

package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/apetresc/mainichigo/internal/render"
)

// The wayland backend is a wallpaper in its own right: a surface on the
// background layer of every output (wlr-layer-shell), as offered by Hyprland,
// Sway, river, niri, Wayfire, labwc, COSMIC and others. Nothing goes through a
// file, stones can fade in, and only the pixels that change are touched.
//
// One goroutine owns everything. It wakes for compositor events, for new
// frames, and for the ticks of a running fade.

func init() { methods["wayland"] = newWayland }

// Opcodes, named after the requests in the protocol XML.
const (
	displaySync        = 0
	displayGetRegistry = 1
	registryBind       = 0

	compositorCreateSurface = 0
	compositorCreateRegion  = 1

	shmCreatePool    = 0
	poolCreateBuffer = 0
	poolDestroy      = 1
	bufferDestroy    = 0

	surfaceDestroy         = 0
	surfaceAttach          = 1
	surfaceFrame           = 3
	surfaceSetOpaqueRegion = 4
	surfaceSetInputRegion  = 5
	surfaceCommit          = 6
	surfaceSetBufferScale  = 8
	surfaceDamageBuffer    = 9

	regionDestroy = 0
	regionAdd     = 1

	layerShellGetSurface      = 0
	layerSurfaceSetSize       = 0
	layerSurfaceSetAnchor     = 1
	layerSurfaceSetExclusive  = 2
	layerSurfaceAckConfigure  = 6
	layerSurfaceDestroy       = 7
	layerBackground           = 0
	anchorAll                 = 1 | 2 | 4 | 8
	viewporterGetViewport     = 1
	viewportDestroy           = 0
	viewportSetDestination    = 2
	fractionalManagerGetScale = 1
	fractionalScaleDestroy    = 0
	formatXRGB8888            = 1
	outputEventMode           = 1
	outputEventDone           = 2
	outputEventScale          = 3
	outputEventName           = 4
)

type wayland struct {
	conn *wlConn
	log  func(string, ...any)

	handlers map[uint32]func(op uint16, a *wlArgs)

	registry, compositor, shm       uint32
	layerShell, viewporter, scaling uint32

	outputs map[uint32]*wlOutput // by registry name
	target  *render.Frame
	fade    time.Duration

	started bool // new outputs should be opened as they appear

	shows chan wlShow
	ticks chan wlTick
	gone  chan struct{}
	stop  chan struct{}
	once  sync.Once
	err   error // why gone was closed
}

type wlShow struct {
	frame render.Frame
	fade  time.Duration
	done  chan error
}

type wlOutput struct {
	w      *wayland
	name   string
	id     uint32 // wl_output
	global uint32

	surface, layer, viewport, fraction uint32

	modeW, modeH int
	logW, logH   int // size the compositor gave the surface
	scale        int // of the output, whole numbers only
	scale120     int // of the surface, in 120ths; 0 if unknown

	canvas *render.Canvas
	buf    *wlBuffer
	spare  *wlBuffer // only while a fade is running
	anim   *wlFade
}

type wlBuffer struct {
	id   uint32
	mem  []byte
	busy bool // the compositor may still be reading it
	dead bool // destroy it once released

	stale []image.Rectangle // where it lags behind the canvas
}

type wlFade struct {
	patch *render.Patch
	old   []render.Piece
	start time.Time
	last  time.Time
	dur   time.Duration
	seq   int // only the latest scheduled step counts
}

type wlTick struct {
	out *wlOutput
	f   *wlFade
	seq int
}

// schedule arranges for the next step of a fade, replacing any earlier plan.
func (out *wlOutput) schedule(f *wlFade, wait time.Duration) {
	f.seq++
	t := wlTick{out, f, f.seq}
	w := out.w
	time.AfterFunc(wait, func() {
		select {
		case w.ticks <- t:
		case <-w.gone:
		}
	})
}

func newWayland(o Options) (Backend, error) {
	conn, err := dialWayland()
	if err != nil {
		return nil, fmt.Errorf("cannot reach the Wayland compositor: %w", err)
	}
	w := &wayland{
		conn: conn, log: o.Log,
		handlers: map[uint32]func(uint16, *wlArgs){},
		outputs:  map[uint32]*wlOutput{},
		shows:    make(chan wlShow),
		ticks:    make(chan wlTick),
		gone:     make(chan struct{}),
		stop:     make(chan struct{}),
	}
	w.handlers[1] = w.onDisplay
	w.registry = conn.newID()
	w.handlers[w.registry] = w.onRegistry
	w.send(1, displayGetRegistry, w.registry)
	// The first round trip lists the globals, the second their properties.
	if err := errors.Join(w.roundTrip(), w.roundTrip()); err != nil {
		conn.sock.Close()
		return nil, err
	}
	if w.compositor == 0 || w.shm == 0 {
		conn.sock.Close()
		return nil, errors.New("the Wayland compositor lacks wl_compositor version 4 or wl_shm")
	}
	if w.layerShell == 0 {
		conn.sock.Close()
		return nil, errors.New("this Wayland compositor has no layer shell, so programs cannot draw its background; set output.method to suit your desktop")
	}
	for _, out := range w.outputs {
		out.open()
	}
	w.started = true
	go w.run()
	return w, nil
}

func (w *wayland) Gone() <-chan struct{} { return w.gone }

func (w *wayland) Show(ctx context.Context, f render.Frame, fade time.Duration) error {
	req := wlShow{f, fade, make(chan error, 1)}
	select {
	case w.shows <- req:
		return <-req.done
	case <-w.gone:
		return w.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *wayland) Close() error {
	w.once.Do(func() { close(w.stop) })
	<-w.gone
	return nil
}

// send ignores errors: if the connection breaks, the reader finds out too.
func (w *wayland) send(object uint32, op uint16, args ...any) { _ = w.conn.send(object, op, args...) }

func (w *wayland) dispatch(m wlMessage) error {
	if m.object == 1 && m.opcode == 0 {
		a := m.args
		object, code, text := a.uint(), a.uint(), a.str()
		return fmt.Errorf("wayland protocol error %d on object %d: %s", code, object, text)
	}
	if h := w.handlers[m.object]; h != nil {
		h(m.opcode, &m.args)
	}
	return nil
}

func (w *wayland) roundTrip() error {
	done := false
	id := w.conn.newID()
	w.handlers[id] = func(uint16, *wlArgs) { done = true }
	w.send(1, displaySync, id)
	for !done {
		m, err := w.conn.read()
		if err != nil {
			return err
		}
		if err := w.dispatch(m); err != nil {
			return err
		}
	}
	return nil
}

func (w *wayland) run() {
	events := make(chan wlMessage)
	broken := make(chan error, 1)
	go func() {
		for {
			m, err := w.conn.read()
			if err != nil {
				broken <- err
				return
			}
			select {
			case events <- m:
			case <-w.gone:
				return
			}
		}
	}()
	defer func() {
		w.conn.sock.Close()
		for _, out := range w.outputs {
			w.freeBuffer(out.buf)
			w.freeBuffer(out.spare)
		}
		close(w.gone)
	}()
	for {
		select {
		case m := <-events:
			if err := w.dispatch(m); err != nil {
				w.err = err
				return
			}
		case req := <-w.shows:
			w.target, w.fade = &req.frame, req.fade
			for _, out := range w.outputs {
				out.show()
			}
			req.done <- nil
		case t := <-w.ticks:
			if t.out.anim == t.f && t.f.seq == t.seq {
				t.out.step()
			}
		case err := <-broken:
			w.err = fmt.Errorf("lost the Wayland compositor: %w", err)
			return
		case <-w.stop:
			return
		}
	}
}

func (w *wayland) onDisplay(op uint16, a *wlArgs) {
	if op == 1 { // delete_id
		id := a.uint()
		delete(w.handlers, id)
		w.conn.free = append(w.conn.free, id)
	}
}

func (w *wayland) onRegistry(op uint16, a *wlArgs) {
	name := a.uint()
	if op == 1 { // global_remove
		if out := w.outputs[name]; out != nil {
			out.close()
			delete(w.outputs, name)
		}
		return
	}
	kind, version := a.str(), a.uint()
	bind := func(want uint32) uint32 {
		id := w.conn.newID()
		w.send(w.registry, registryBind, name, kind, min(version, want), id)
		return id
	}
	switch kind {
	case "wl_compositor":
		if version >= 4 {
			w.compositor = bind(4)
		}
	case "wl_shm":
		w.shm = bind(1)
	case "zwlr_layer_shell_v1":
		w.layerShell = bind(1)
	case "wp_viewporter":
		w.viewporter = bind(1)
	case "wp_fractional_scale_manager_v1":
		w.scaling = bind(1)
	case "wl_output":
		out := &wlOutput{w: w, global: name, scale: 1}
		out.id = bind(4)
		w.outputs[name] = out
		w.handlers[out.id] = out.onOutput
		if w.started {
			out.open()
		}
	}
}

func (out *wlOutput) onOutput(op uint16, a *wlArgs) {
	switch op {
	case outputEventMode:
		if flags := a.uint(); flags&1 != 0 { // the current mode
			out.modeW, out.modeH = a.int(), a.int()
		}
	case outputEventScale:
		out.scale = max(1, a.int())
	case outputEventName:
		out.name = a.str()
	case outputEventDone:
		if out.canvas != nil {
			out.resize()
		}
	}
}

// open puts a surface on the background layer of the output.
func (out *wlOutput) open() {
	w := out.w
	out.surface = w.conn.newID()
	w.send(w.compositor, compositorCreateSurface, out.surface)

	// Clicks belong to whatever is behind us.
	region := w.conn.newID()
	w.send(w.compositor, compositorCreateRegion, region)
	w.send(out.surface, surfaceSetInputRegion, region)
	w.send(region, regionDestroy)

	if w.viewporter != 0 && w.scaling != 0 {
		out.viewport = w.conn.newID()
		w.send(w.viewporter, viewporterGetViewport, out.viewport, out.surface)
		out.fraction = w.conn.newID()
		w.handlers[out.fraction] = func(_ uint16, a *wlArgs) {
			out.scale120 = a.int()
			out.resize()
		}
		w.send(w.scaling, fractionalManagerGetScale, out.fraction, out.surface)
	}

	out.layer = w.conn.newID()
	w.handlers[out.layer] = out.onLayer
	w.send(w.layerShell, layerShellGetSurface, out.layer, out.surface, out.id, uint32(layerBackground), "mainichigo")
	w.send(out.layer, layerSurfaceSetSize, uint32(0), uint32(0))
	w.send(out.layer, layerSurfaceSetAnchor, uint32(anchorAll))
	w.send(out.layer, layerSurfaceSetExclusive, int32(-1)) // go under the bars
	w.send(out.surface, surfaceCommit)
}

func (out *wlOutput) onLayer(op uint16, a *wlArgs) {
	switch op {
	case 0: // configure
		serial := a.uint()
		out.logW, out.logH = a.int(), a.int()
		out.w.send(out.layer, layerSurfaceAckConfigure, serial)
		out.resize()
	case 1: // closed
		out.close()
	}
}

func (out *wlOutput) close() {
	if out.surface == 0 {
		return
	}
	w := out.w
	out.anim = nil
	if out.fraction != 0 {
		w.send(out.fraction, fractionalScaleDestroy)
		w.send(out.viewport, viewportDestroy)
	}
	w.send(out.layer, layerSurfaceDestroy)
	w.send(out.surface, surfaceDestroy)
	out.drop(out.buf)
	out.drop(out.spare)
	out.surface, out.layer, out.viewport, out.fraction = 0, 0, 0, 0
	out.canvas, out.buf, out.spare = nil, nil, nil
}

// size is the surface in physical pixels. A buffer of exactly this size is
// shown one to one, so nothing is ever blurred by scaling.
func (out *wlOutput) size() (int, int) {
	if out.viewport != 0 && out.scale120 > 0 {
		return (out.logW*out.scale120 + 60) / 120, (out.logH*out.scale120 + 60) / 120
	}
	return out.logW * out.scale, out.logH * out.scale
}

// resize is called whenever the size might have changed.
func (out *wlOutput) resize() {
	if out.surface == 0 || out.logW == 0 || out.logH == 0 || out.w.target == nil {
		return
	}
	if w, h := out.size(); out.canvas == nil || out.canvas.W != w || out.canvas.H != h {
		out.show()
	}
}

// show moves the output to the current target frame.
func (out *wlOutput) show() {
	w := out.w
	if out.surface == 0 || out.logW == 0 || out.logH == 0 || w.target == nil {
		return
	}
	out.settle()
	pw, ph := out.size()
	if out.canvas == nil || out.canvas.W != pw || out.canvas.H != ph {
		buf, err := w.newBuffer(pw, ph)
		if err != nil {
			w.log("cannot allocate a %dx%d picture: %v", pw, ph, err)
			return
		}
		out.drop(out.buf)
		out.drop(out.spare)
		out.buf, out.spare = buf, nil
		out.canvas = &render.Canvas{W: pw, H: ph, Pix: buf.mem, Stride: pw * 4, Order: render.BGRX}
		out.canvas.Update(*w.target)
		if out.viewport != 0 && out.scale120 > 0 {
			w.send(out.viewport, viewportSetDestination, int32(out.logW), int32(out.logH))
			w.send(out.surface, surfaceSetBufferScale, int32(1))
		} else {
			w.send(out.surface, surfaceSetBufferScale, int32(out.scale))
		}
		// Say that the surface is opaque so nothing below it is drawn.
		region := w.conn.newID()
		w.send(w.compositor, compositorCreateRegion, region)
		w.send(region, regionAdd, int32(0), int32(0), int32(out.logW), int32(out.logH))
		w.send(out.surface, surfaceSetOpaqueRegion, region)
		w.send(region, regionDestroy)
		out.commit(nil)
		return
	}

	patch := out.canvas.Diff(*w.target)
	if patch.Area() == 0 {
		out.canvas.Apply(patch)
		return
	}
	if w.fade <= 0 {
		out.writable()
		out.canvas.Apply(patch)
		out.commit(patch)
		out.rest()
		return
	}
	now := time.Now()
	out.anim = &wlFade{patch: patch, old: out.canvas.Copy(patch), start: now, last: now, dur: w.fade}
	out.schedule(out.anim, 0)
}

// settle jumps to the end of a running fade.
func (out *wlOutput) settle() {
	if f := out.anim; f != nil {
		out.anim = nil
		out.writable()
		out.canvas.Apply(f.patch)
		out.commit(f.patch)
	}
}

// step draws one frame of a fade.
func (out *wlOutput) step() {
	f := out.anim
	if f == nil {
		return
	}
	t := float64(time.Since(f.start)) / float64(f.dur)
	if t >= 1 {
		out.settle()
		out.rest()
		// A whole-screen fade leaves tens of megabytes behind, which an idle
		// program would otherwise sit on for minutes.
		if f.patch.Area() > 1<<20 {
			f.patch, f.old = nil, nil
			debug.FreeOSMemory()
		}
		return
	}
	t = t * t * (3 - 2*t)
	out.writable()
	for i, q := range f.patch.Pieces {
		blend(out.canvas, q, f.old[i].Pix, uint32(t*256))
	}
	f.last = time.Now()

	id := out.w.conn.newID()
	out.w.handlers[id] = func(uint16, *wlArgs) {
		if out.anim == f {
			// Draw at the screen's own rate if the area is small, and at 30
			// frames a second if it is most of the screen.
			gap := time.Duration(0)
			if f.patch.Area() > out.canvas.W*out.canvas.H/6 {
				gap = 33*time.Millisecond - time.Since(f.last)
			}
			out.schedule(f, gap)
		}
	}
	out.w.send(out.surface, surfaceFrame, id)
	out.commit(f.patch)
	// A hidden surface gets no callbacks; finish on our own clock then.
	out.schedule(f, f.dur+250*time.Millisecond)
}

// blend sets one piece of a patch to a mix of old and new, k/256 of the way.
func blend(c *render.Canvas, p render.Piece, old []byte, k uint32) {
	rows := p.Rect.Dy()
	workers := min(runtime.GOMAXPROCS(0), 1+len(old)/(1<<20))
	var wg sync.WaitGroup
	for n := range workers {
		wg.Go(func() {
			for y := rows * n / workers; y < rows*(n+1)/workers; y++ {
				a, b := old[y*p.Stride:][:p.Stride], p.Pix[y*p.Stride:][:p.Stride]
				d := c.Row(p.Rect, y)
				for i := range d {
					d[i] = byte((uint32(a[i])*(256-k) + uint32(b[i])*k + 128) >> 8)
				}
			}
		})
	}
	wg.Wait()
}

// commit shows the canvas, telling the compositor which parts are new. Nil
// means all of it.
func (out *wlOutput) commit(p *render.Patch) {
	w := out.w
	out.buf.busy = true
	w.send(out.surface, surfaceAttach, out.buf.id, int32(0), int32(0))
	damage := func(r image.Rectangle) {
		w.send(out.surface, surfaceDamageBuffer, int32(r.Min.X), int32(r.Min.Y), int32(r.Dx()), int32(r.Dy()))
	}
	if p == nil {
		damage(image.Rect(0, 0, out.canvas.W, out.canvas.H))
	} else {
		for _, q := range p.Pieces {
			damage(q.Rect)
			// A fade repaints the same few pieces over and over.
			if s := out.spare; s != nil && !slices.Contains(s.stale, q.Rect) {
				s.stale = append(s.stale, q.Rect)
			}
		}
	}
	w.send(out.surface, surfaceCommit)
}

// writable makes sure the compositor is not reading the canvas. Most copy
// shared memory to the GPU and hand it back at once, so there is nothing to do.
// Those that hold on to it get two buffers in turn, and moving between them
// copies only what the other one missed.
func (out *wlOutput) writable() {
	if !out.buf.busy {
		return
	}
	next := out.spare
	if next != nil && !next.busy {
		for _, r := range next.stale {
			for y := r.Min.Y; y < r.Max.Y; y++ {
				at := y*out.canvas.Stride + r.Min.X*4
				copy(next.mem[at:][:r.Dx()*4], out.buf.mem[at:])
			}
		}
	} else {
		var err error
		if next, err = out.w.newBuffer(out.canvas.W, out.canvas.H); err != nil {
			return // a little tearing beats a frozen wallpaper
		}
		copy(next.mem, out.buf.mem)
		out.drop(out.spare)
	}
	next.stale = nil
	out.buf, out.spare = next, out.buf
	out.canvas.Pix = next.mem
}

// rest gives back the second buffer, since the next move is minutes away.
func (out *wlOutput) rest() {
	out.drop(out.spare)
	out.spare = nil
}

func (w *wayland) newBuffer(width, height int) (*wlBuffer, error) {
	size := width * height * 4
	f, err := shmFile(size)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mem, err := unix.Mmap(int(f.Fd()), 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	pool := w.conn.newID()
	w.send(w.shm, shmCreatePool, pool, wlFD(f.Fd()), int32(size))
	b := &wlBuffer{id: w.conn.newID(), mem: mem}
	w.send(pool, poolCreateBuffer, b.id, int32(0), int32(width), int32(height), int32(width*4), uint32(formatXRGB8888))
	w.send(pool, poolDestroy)
	w.handlers[b.id] = func(uint16, *wlArgs) { // release
		b.busy = false
		if b.dead {
			w.freeBuffer(b)
		}
	}
	return b, nil
}

// drop retires a buffer, waiting for the compositor to let go of it first.
func (out *wlOutput) drop(b *wlBuffer) {
	if b == nil {
		return
	}
	if b.busy {
		b.dead = true
		return
	}
	out.w.freeBuffer(b)
}

func (w *wayland) freeBuffer(b *wlBuffer) {
	if b == nil || b.mem == nil {
		return
	}
	w.send(b.id, bufferDestroy)
	_ = unix.Munmap(b.mem)
	b.mem = nil
}

// waylandScreen asks the compositor for the size of the largest output, for
// desktops where the picture goes through a file.
func waylandScreen() (int, int, error) {
	conn, err := dialWayland()
	if err != nil {
		return 0, 0, err
	}
	defer conn.sock.Close()
	w := &wayland{conn: conn, handlers: map[uint32]func(uint16, *wlArgs){}, outputs: map[uint32]*wlOutput{}}
	w.handlers[1] = w.onDisplay
	w.registry = conn.newID()
	w.handlers[w.registry] = w.onRegistry
	w.send(1, displayGetRegistry, w.registry)
	if err := errors.Join(w.roundTrip(), w.roundTrip()); err != nil {
		return 0, 0, err
	}
	bw, bh := 0, 0
	for _, out := range w.outputs {
		if out.modeW*out.modeH > bw*bh {
			bw, bh = out.modeW, out.modeH
		}
	}
	if bw == 0 {
		return 0, 0, errors.New("the Wayland compositor reports no screens")
	}
	return bw, bh, nil
}
