package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

func init() {
	methods["macos"] = func(o Options) (Backend, error) {
		return &fileBackend{dir: o.CacheDir, size: ScreenSize, set: setMac, log: o.Log}, nil
	}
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
