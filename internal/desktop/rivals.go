package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Rivals names other wallpaper programs that are running, on systems with a
// Linux-style /proc. Two of them stacked on the same layer look like a bug.
func Rivals() []string {
	known := []string{"hyprpaper", "swaybg", "swww-daemon", "awww-daemon", "mpvpaper", "wpaperd", "wbg", "xwinwrap", "nitrogen", "variety"}
	files, _ := filepath.Glob("/proc/[0-9]*/comm")
	var out []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if name := strings.TrimSpace(string(data)); err == nil && slices.Contains(known, name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}
