package desktop

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	systemParametersInfo = user32.NewProc("SystemParametersInfoW")
	getSystemMetrics     = user32.NewProc("GetSystemMetrics")
	setDPIAware          = user32.NewProc("SetProcessDPIAware")
)

func init() {
	methods["windows"] = func(o Options) (Backend, error) {
		// "Fill", so the picture also suits screens of other shapes.
		if k, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\Desktop`, registry.SET_VALUE); err == nil {
			err = errors.Join(k.SetStringValue("WallpaperStyle", "10"), k.SetStringValue("TileWallpaper", "0"))
			k.Close()
			if err != nil {
				o.Log("cannot choose how the wallpaper fits: %v", err)
			}
		}
		return &fileBackend{dir: o.CacheDir, size: ScreenSize, set: setWindows, log: o.Log}, nil
	}
}

func setWindows(_ context.Context, path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	const (
		setDeskWallpaper = 0x0014
		updateIniFile    = 1
		sendChange       = 2
	)
	if ok, _, err := systemParametersInfo.Call(setDeskWallpaper, 0, uintptr(unsafe.Pointer(p)), updateIniFile|sendChange); ok == 0 {
		return fmt.Errorf("Windows refused the picture: %w", err)
	}
	return nil
}

// ScreenSize returns the size of the main screen in physical pixels.
func ScreenSize() (int, int, error) {
	setDPIAware.Call() // or we would be told a scaled-down size
	w, _, _ := getSystemMetrics.Call(0)
	h, _, _ := getSystemMetrics.Call(1)
	if w == 0 || h == 0 {
		return 0, 0, errors.New("Windows reports no screen")
	}
	return int(w), int(h), nil
}
