package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

func init() {
	methods["macos"] = func(o Options) (Backend, error) {
		return newMac(o, setMac, watchSpaces), nil
	}
}

// macBackend shows the picture on every Space. macOS keeps a wallpaper for
// each one and only lets a program change those in view, so the others get
// the picture when the user switches to them.
type macBackend struct {
	fileBackend
	stop context.CancelFunc
	done chan struct{}

	mu   sync.Mutex
	path string // the latest picture
	prev string // the one before it, under the other name
}

func newMac(o Options, set func(context.Context, string) error, watch func(context.Context, func()) error) *macBackend {
	ctx, stop := context.WithCancel(context.Background())
	b := &macBackend{stop: stop, done: make(chan struct{})}
	b.fileBackend = fileBackend{dir: o.CacheDir, size: ScreenSize, log: o.Log,
		set: func(ctx context.Context, path string) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			if path != b.path {
				b.prev, b.path = b.path, path
			}
			return set(ctx, path)
		}}

	switched := make(chan struct{}, 1)
	go func() {
		for {
			err := watch(ctx, func() {
				select {
				case switched <- struct{}{}:
				default: // one is already waiting, and will do for both
				}
			})
			if ctx.Err() != nil {
				return
			}
			o.Log("cannot tell when you switch Spaces, trying again in a minute: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}()
	go func() {
		defer close(b.done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-switched:
			}
			b.mu.Lock()
			// This Space may have an old picture under the latest name, and
			// macOS would see nothing to do. Going through the other name
			// makes it look again. New names would too, but macOS keeps a
			// copy of every one it has seen, at some 20 MB each.
			for _, path := range []string{b.prev, b.path} {
				if path == "" {
					continue
				}
				if err := set(ctx, path); err != nil && ctx.Err() == nil {
					o.Log("cannot change the wallpaper of this Space: %v", err)
				}
			}
			b.mu.Unlock()
		}
	}()
	return b
}

func (b *macBackend) Close() error {
	b.stop()
	<-b.done
	return nil
}

// watchSpaces calls switched once at the start, and then each time another
// Space comes into view. It returns when the context ends or the helper fails.
//
// The helper talks through console.log, which goes to standard error. Do not
// use NSFileHandle instead: on macOS 27 it works for events of our own, but
// what it writes when macOS reports a real switch never arrives.
func watchSpaces(ctx context.Context, switched func()) error {
	cmd := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", `
ObjC.import("AppKit");
ObjC.registerSubclass({name: "SpaceWatcher", methods: {"switched:": {
  types: ["void", ["id"]],
  implementation: () => console.log("switched"),
}}});
const watcher = $.SpaceWatcher.alloc.init;
$.NSWorkspace.sharedWorkspace.notificationCenter.addObserverSelectorNameObject(
  watcher, "switched:", $.NSWorkspaceActiveSpaceDidChangeNotification, $());
watcher.performSelectorWithObjectAfterDelay("switched:", $(), 0);
$.NSRunLoop.currentRunLoop.run;`)
	out, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	said := ""
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if lines.Text() == "switched" {
			switched()
		} else {
			said = lines.Text()
		}
	}
	err = cmd.Wait()
	return fmt.Errorf("osascript stopped: %v: %s", err, said)
}

// Both scripts reach AppKit through JavaScript for Automation. Unlike asking
// Finder or System Events, that needs no permission from the user.

func setMac(ctx context.Context, path string) error {
	quoted, err := json.Marshal(path)
	if err != nil {
		return err
	}
	return command(ctx, "osascript", "-l", "JavaScript", "-e", `
ObjC.import("AppKit");
const url = $.NSURL.fileURLWithPath(`+string(quoted)+`);
const screens = $.NSScreen.screens;
for (let i = 0; i < screens.count; i++) {
  const ok = $.NSWorkspace.sharedWorkspace.setDesktopImageURLForScreenOptionsError(url, screens.objectAtIndex(i), $({}), null);
  if (!ok) throw new Error("macOS refused the picture");
}`)
}

// ScreenSize returns the size of the largest screen in physical pixels.
func ScreenSize() (w, h int, err error) {
	out, err := exec.Command("osascript", "-l", "JavaScript", "-e", `
ObjC.import("AppKit");
const screens = $.NSScreen.screens;
let best = [0, 0];
for (let i = 0; i < screens.count; i++) {
  const s = screens.objectAtIndex(i), k = s.backingScaleFactor;
  const w = Math.round(s.frame.size.width * k), h = Math.round(s.frame.size.height * k);
  if (w * h > best[0] * best[1]) best = [w, h];
}
best.join(" ")`).Output()
	if err != nil {
		return 0, 0, err
	}
	_, err = fmt.Sscan(strings.TrimSpace(string(out)), &w, &h)
	return w, h, err
}
