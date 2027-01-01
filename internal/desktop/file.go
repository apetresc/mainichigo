package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/source"
)

// fileBackend writes a picture and tells the desktop to use it.
type fileBackend struct {
	dir  string
	size func() (int, int, error)
	name func() string // picks a file name; if nil, two take turns
	png  bool          // for programs that may not expect a JPEG
	set  func(ctx context.Context, path string) error
	log  func(string, ...any)
	odd  bool
	owed bool // the desktop has yet to accept the latest picture
	view *render.Canvas
}

// lastWasOdd reports whether wallpaper-b.jpg is the latest picture in dir, so
// that a new process does not begin with the name the desktop already has.
func lastWasOdd(dir string) bool {
	b, err := os.Stat(filepath.Join(dir, "wallpaper-b.jpg"))
	if err != nil {
		return false
	}
	a, err := os.Stat(filepath.Join(dir, "wallpaper-a.jpg"))
	return err != nil || b.ModTime().After(a.ModTime())
}

func (b *fileBackend) Gone() <-chan struct{} { return nil }
func (b *fileBackend) Close() error          { return nil }

func (b *fileBackend) Show(ctx context.Context, f render.Frame, _ time.Duration) error {
	w, h, err := b.size()
	if err != nil || w <= 0 || h <= 0 {
		b.log("cannot find the screen size, assuming 1920x1080: %v", err)
		w, h = 1920, 1080
	}
	if b.view == nil || b.view.W != w || b.view.H != h {
		b.view = render.NewCanvas(w, h, render.RGBA)
	}
	if len(b.view.Update(f)) == 0 && !b.owed {
		return nil
	}
	b.owed = true
	// Desktops notice a new name more reliably than new contents, so take
	// turns between two files.
	b.odd = !b.odd
	name, save := "wallpaper-a", SaveJPEG
	if b.odd {
		name = "wallpaper-b"
	}
	if b.name != nil {
		name = b.name()
	}
	if b.png {
		name, save = name+".png", SavePNG
	} else {
		name += ".jpg"
	}
	path := filepath.Join(b.dir, name)
	if err := save(path, b.view); err != nil {
		return err
	}
	if err := b.set(ctx, path); err != nil {
		return err
	}
	b.owed = false
	if b.name == nil && !b.png {
		// Version 1.1.0 left these behind.
		os.Remove(filepath.Join(b.dir, "wallpaper-a.png"))
		os.Remove(filepath.Join(b.dir, "wallpaper-b.png"))
	}
	return nil
}

// SavePNG writes an RGBA canvas to a file in one step.
func SavePNG(path string, c *render.Canvas) error {
	img := &image.RGBA{Pix: c.Pix, Stride: c.Stride, Rect: image.Rect(0, 0, c.W, c.H)}
	var b bytes.Buffer
	b.Grow(c.W * c.H * 3)
	// Film grain does not compress, so do not spend long trying.
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
		return err
	}
	return source.WriteFile(path, b.Bytes())
}

// SaveJPEG does the same in a sixth of the space or less. Film grain is most of
// a PNG, and nobody can see which grain is a little off.
func SaveJPEG(path string, c *render.Canvas) error {
	img := &image.RGBA{Pix: c.Pix, Stride: c.Stride, Rect: image.Rect(0, 0, c.W, c.H)}
	var b bytes.Buffer
	b.Grow(c.W * c.H / 2)
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		return err
	}
	return source.WriteFile(path, b.Bytes())
}

func newCommand(o Options) (Backend, error) {
	if o.Command == "" {
		return nil, fmt.Errorf(`output.method = "command" needs output.command, for example "feh --bg-fill {}"`)
	}
	return &fileBackend{dir: o.CacheDir, size: ScreenSize, png: true, log: o.Log, set: func(ctx context.Context, path string) error {
		line := strings.ReplaceAll(o.Command, "{}", shellQuote(path))
		if !strings.Contains(o.Command, "{}") {
			line += " " + shellQuote(path)
		}
		return run(source.Shell(ctx, line))
	}}, nil
}

func shellQuote(s string) string {
	if os.PathSeparator == '\\' {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
