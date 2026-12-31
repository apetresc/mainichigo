package desktop

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// This file is the little of AppKit that we need, called without cgo so that
// releases can still be built on any system.

// AppKit belongs to the thread the program started on. Keep main there.
func init() { runtime.LockOSThread() }

var appkit struct {
	hosted atomic.Bool   // Main is running
	needed chan struct{} // closed when Main should start the event loop
	start  sync.Once

	// Set by load.
	mainQueue    uintptr
	dispatchSync func(queue, context, work uintptr)
	session      func() uintptr
	release      func(uintptr)

	mu   sync.Mutex // held while a job is handed to the main thread
	job  func()
	work uintptr // a C function that runs job
}

func init() { appkit.needed = make(chan struct{}) }

// load opens the frameworks. Commands that draw nothing never call it.
var load = sync.OnceValue(func() error {
	const frameworks = "/System/Library/Frameworks/"
	open := func(path string) uintptr {
		h, err := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			panic(err)
		}
		return h
	}
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("cannot use AppKit: %v", r)
			}
		}()
		open(frameworks + "AppKit.framework/AppKit")
		cg := open(frameworks + "CoreGraphics.framework/CoreGraphics")
		cf := open(frameworks + "CoreFoundation.framework/CoreFoundation")
		system := open("/usr/lib/libSystem.B.dylib")
		purego.RegisterLibFunc(&appkit.session, cg, "CGSessionCopyCurrentDictionary")
		purego.RegisterLibFunc(&appkit.release, cf, "CFRelease")
		purego.RegisterLibFunc(&appkit.dispatchSync, system, "dispatch_sync_f")
		if appkit.mainQueue, err = purego.Dlsym(system, "_dispatch_main_q"); err != nil {
			return
		}
		appkit.work = purego.NewCallback(func(uintptr) uintptr { appkit.job(); return 0 })
	}()
	return err
})

// Main runs f, and lends AppKit the main thread if f turns out to need it.
// AppKit only hears about changes to Spaces and screens from its event loop.
func Main(f func() error) error {
	appkit.hosted.Store(true)
	done := make(chan error, 1)
	go func() {
		err := f()
		// From here on nothing may wait for the event loop.
		running := true
		appkit.start.Do(func() { running = false })
		if running {
			handOver(stopLoop) // even if the user has logged out by now
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-appkit.needed:
	}
	pooled(func() {
		app := class("NSApplication").Send(sel("sharedApplication"))
		app.Send(sel("setActivationPolicy:"), 2) // prohibited: no Dock icon, never in front
		app.Send(sel("run"))
	})
	return <-done
}

// stopLoop ends the event loop. It only looks after its next event, so it
// also gets one.
func stopLoop() {
	app := class("NSApplication").Send(sel("sharedApplication"))
	app.Send(sel("stop:"), objc.ID(0))
	const applicationDefined = 15
	event := class("NSEvent").Send(
		sel("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:"),
		uint(applicationDefined), point{}, uint(0), float64(0), 0, objc.ID(0), int16(0), 0, 0)
	app.Send(sel("postEvent:atStart:"), event, true)
}

// onMain runs f on the main thread and waits for it. Outside Main there is no
// event loop to run it, and it runs right here.
func onMain(f func() error) error {
	if err := load(); err != nil {
		return err
	}
	// Without a graphical login, for example over ssh, AppKit may abort.
	s := appkit.session()
	if s == 0 {
		return errors.New("nobody is logged in to the desktop")
	}
	appkit.release(s)

	var err error
	job := func() { pooled(func() { err = f() }) }
	if !appkit.hosted.Load() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		job()
		return err
	}
	appkit.start.Do(func() { close(appkit.needed) })
	handOver(job)
	return err
}

// handOver has the event loop run job, and waits for it.
func handOver(job func()) {
	appkit.mu.Lock()
	defer appkit.mu.Unlock()
	appkit.job = job
	appkit.dispatchSync(appkit.mainQueue, 0, appkit.work)
}

// pooled frees the temporary objects that f makes.
func pooled(f func()) {
	pool := class("NSAutoreleasePool").Send(sel("new"))
	defer pool.Send(sel("drain"))
	f()
}

type point struct{ X, Y float64 }
type rect struct{ X, Y, W, H float64 }

var sel = objc.RegisterName

func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }

func nsString(s string) objc.ID { return class("NSString").Send(sel("stringWithUTF8String:"), s) }

func goString(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, sel("UTF8String"))
}
