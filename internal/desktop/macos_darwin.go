package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

func init() {
	methods["macos"] = func(o Options) (Backend, error) {
		b := newMac(o, setMac, showing)
		if o.AllSpaces {
			if err := onMain(func() error { b.unwatch = watchSpaces(b.switched); return nil }); err != nil {
				return nil, err
			}
		}
		return b, nil
	}
}

// macBackend sets the wallpaper through AppKit. macOS keeps one for each Space
// and only lets a program change those in view. To reach the others, it can
// wait for the user to switch to them.
//
// macOS goes by the name of a file. It does not look again if the contents
// change, nor for some seconds after another picture took its place. New names
// all the time would work, but it keeps a copy of every one it has seen, at
// some 20 MB each. So each picture has two names, and a Space that shows the
// one gets the other. The next picture has two different ones.
type macBackend struct {
	fileBackend
	put     func(path string) error
	shows   func(path string) bool // whether any screen has it now
	unwatch func()

	// The latest picture and its other name. They belong to the main thread.
	path, twin string
}

func newMac(o Options, put func(string) error, shows func(string) bool) *macBackend {
	b := &macBackend{put: put, shows: shows}
	b.fileBackend = fileBackend{dir: o.CacheDir, size: ScreenSize, log: o.Log,
		set: func(_ context.Context, path string) error {
			twin := strings.TrimSuffix(path, ".png") + "2.png"
			if err := link(path, twin); err != nil {
				return err
			}
			return onMain(func() error {
				b.path, b.twin = path, twin
				return b.refresh()
			})
		}}
	return b
}

// link gives a file a second name, taking it from any other file.
func link(path, name string) error {
	tmp := name + ".tmp"
	os.Remove(tmp)
	if err := os.Link(path, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// refresh puts the latest picture on the Space in view.
func (b *macBackend) refresh() error {
	if b.shows(b.path) {
		return b.put(b.twin)
	}
	return b.put(b.path)
}

// switched brings the Space that just came into view up to date.
func (b *macBackend) switched() {
	if b.path == "" {
		return // the first picture is still being drawn
	}
	if err := b.refresh(); err != nil {
		b.log("cannot change the wallpaper of this Space: %v", err)
	}
}

func (b *macBackend) Close() error {
	if b.unwatch == nil {
		return nil
	}
	return onMain(func() error { b.unwatch(); b.unwatch = nil; return nil })
}

// watchSpaces calls switched on the main thread each time another Space comes
// into view, until the function it returns is called. It costs nothing in
// between: macOS wakes us up.
func watchSpaces(switched func()) (stop func()) {
	center := class("NSWorkspace").Send(sel("sharedWorkspace")).Send(sel("notificationCenter"))
	block := objc.NewBlock(func(objc.Block, objc.ID) { pooled(switched) })
	token := center.Send(sel("addObserverForName:object:queue:usingBlock:"),
		nsString("NSWorkspaceActiveSpaceDidChangeNotification"), objc.ID(0), objc.ID(0), block)
	token.Send(sel("retain"))
	return func() {
		center.Send(sel("removeObserver:"), token)
		token.Send(sel("release"))
		block.Release()
	}
}

// setMac changes the wallpaper of the Space in view on every screen. Unlike
// asking Finder or System Events, this needs no permission from the user.
func setMac(path string) error {
	url := class("NSURL").Send(sel("fileURLWithPath:"), nsString(path))
	workspace := class("NSWorkspace").Send(sel("sharedWorkspace"))
	options := class("NSDictionary").Send(sel("dictionary"))
	for _, screen := range screens() {
		var problem objc.ID
		if !objc.Send[bool](workspace, sel("setDesktopImageURL:forScreen:options:error:"), url, screen, options, unsafe.Pointer(&problem)) {
			return fmt.Errorf("macOS refused the picture: %s", goString(problem.Send(sel("localizedDescription"))))
		}
	}
	return nil
}

// showing tells whether any screen has this wallpaper in the Space in view.
func showing(path string) bool {
	workspace := class("NSWorkspace").Send(sel("sharedWorkspace"))
	for _, screen := range screens() {
		if goString(workspace.Send(sel("desktopImageURLForScreen:"), screen).Send(sel("path"))) == path {
			return true
		}
	}
	return false
}

func screens() []objc.ID {
	list := class("NSScreen").Send(sel("screens"))
	all := make([]objc.ID, objc.Send[uint](list, sel("count")))
	for i := range all {
		all[i] = list.Send(sel("objectAtIndex:"), uint(i))
	}
	return all
}

// ScreenSize returns the size of the largest screen in physical pixels.
func ScreenSize() (w, h int, err error) {
	err = onMain(func() error {
		for _, s := range screens() {
			k, f := objc.Send[float64](s, sel("backingScaleFactor")), objc.Send[rect](s, sel("frame"))
			if sw, sh := int(math.Round(f.W*k)), int(math.Round(f.H*k)); sw*sh > w*h {
				w, h = sw, sh
			}
		}
		if w == 0 {
			return errors.New("no screen is connected")
		}
		return nil
	})
	return w, h, err
}
