package desktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

func init() {
	methods["macos"] = func(o Options) (Backend, error) {
		b := newMac(o, setMac, namesInUse)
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
// macOS goes by the name of a file. It loads a name once, and keeps that for as
// long as any Space has it and a few seconds more, whatever happens to the
// file. So a picture never takes a name that a Space still has. New names all
// the time would do too, but macOS stores a copy of each, at some 20 MB.
type macBackend struct {
	fileBackend
	put     func(path string) error
	inUse   func() (map[string]bool, error)
	unwatch func()

	before map[string]bool // the names in use when the last one was picked
	blind  bool            // we have said that we cannot tell
	path   string          // the latest picture; belongs to the main thread
}

func newMac(o Options, put func(string) error, inUse func() (map[string]bool, error)) *macBackend {
	b := &macBackend{put: put, inUse: inUse}
	b.fileBackend = fileBackend{dir: o.CacheDir, size: ScreenSize, log: o.Log, name: b.pick,
		set: func(_ context.Context, path string) error {
			return onMain(func() error {
				b.path = path
				return b.put(path)
			})
		}}
	return b
}

// pick finds a name that macOS has forgotten. There are never many more than
// there are Spaces.
func (b *macBackend) pick() string {
	now, err := b.inUse()
	if err != nil && !b.blind {
		b.blind = true
		b.log("cannot tell which pictures other Spaces have, so they may show an old board: %v", err)
	}
	if now == nil {
		now = map[string]bool{}
	}
	if b.path != "" {
		if now[filepath.Base(b.path)] {
			b.tidy(now)
		}
		now[filepath.Base(b.path)] = true // the list may be a moment behind
	}
	defer func() { b.before = now }()
	for i := 1; ; i++ {
		name := fmt.Sprintf("wallpaper-%d", i)
		if file := name + ".jpg"; !now[file] && !b.before[file] {
			return name
		}
	}
}

// tidy deletes the pictures that no Space has any more. Only call it when the
// list has the latest one, as a sign that it can be relied on.
func (b *macBackend) tidy(now map[string]bool) {
	files, _ := os.ReadDir(b.dir)
	for _, f := range files {
		if name := f.Name(); ourNames.FindString(name) == name && !now[name] && !b.before[name] {
			os.Remove(filepath.Join(b.dir, name))
		}
	}
}

// switched brings the Space that just came into view up to date.
func (b *macBackend) switched() {
	if b.path == "" {
		return // the first picture is still being drawn
	}
	if err := b.put(b.path); err != nil {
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
		if goString(workspace.Send(sel("desktopImageURLForScreen:"), screen).Send(sel("path"))) == path {
			continue
		}
		var problem objc.ID
		if !objc.Send[bool](workspace, sel("setDesktopImageURL:forScreen:options:error:"), url, screen, options, unsafe.Pointer(&problem)) {
			return fmt.Errorf("macOS refused the picture: %s", goString(problem.Send(sel("localizedDescription"))))
		}
	}
	return nil
}

// ourNames also matches those of version 1.1.0, which were a.png and b.png.
var ourNames = regexp.MustCompile(`wallpaper-([0-9]+|[ab])\.(jpg|png)`)

// namesInUse returns the names of ours that any Space has, in view or not.
// Nothing in AppKit tells, but macOS writes it down in a file. That is not
// documented and could change, so look for the names and trust nothing else.
func namesInUse() (map[string]bool, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(home, "Library/Application Support/com.apple.wallpaper/Store/Index.plist"))
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, name := range ourNames.FindAll(data, -1) {
		names[string(name)] = true
	}
	return names, nil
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
