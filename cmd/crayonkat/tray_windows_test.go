package main

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// newTestTray is a tray without the real icon, because a test computer may have
// no taskbar.
func newTestTray(t *testing.T, ctx context.Context) (tr *tray, quits *int) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	quits = new(int)
	tr, err := newTray(ctx, newBackground(filepath.Join(t.TempDir(), "background.json")), func() { *quits++ },
		func(uintptr, notifyIcon) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	return tr, quits
}

// within fails the test instead of hanging it.
func within(t *testing.T, tr *tray, cancel context.CancelFunc) {
	t.Helper()
	timer := time.AfterFunc(5*time.Second, func() { t.Error("it waits forever"); cancel() })
	t.Cleanup(func() { timer.Stop() })
}

func TestTrayOpens(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, _ := newTestTray(t, ctx)
	within(t, tr, cancel)
	if !tr.stays() {
		t.Fatal("closing the window would stop CrayonKat")
	}
	for range 2 { // More than once.
		post(tr.hwnd, msgTray, 0, msgLeftUp)
		if !tr.wait() {
			t.Fatal("a click on the icon didn't open it")
		}
	}
	// What a second start of CrayonKat sends.
	if findTray() == 0 { // It can be the one of an installed CrayonKat.
		t.Error("a second start wouldn't find it")
	}
	post(tr.hwnd, msgOpen, 0, 0)
	if !tr.wait() {
		t.Error("a second start didn't open it")
	}
}

// The taskbar sends its messages instead of posting them. Windows handles those
// inside of GetMessage, which goes on waiting. So a click did nothing until
// something else came along.
func TestTrayOpensOnRealClick(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, _ := newTestTray(t, ctx)
	within(t, tr, cancel)
	if !tr.stays() {
		t.Fatal("closing the window would stop CrayonKat")
	}
	// From another thread, and once it waits.
	time.AfterFunc(50*time.Millisecond, func() { send(tr.hwnd, msgTray, 0, msgLeftUp) })
	if !tr.wait() {
		t.Fatal("a click on the icon didn't open it")
	}
	// A new taskbar that takes no icon: the window has to come back.
	tr.show = func(do uintptr, _ notifyIcon) bool { return do == iconDelete }
	time.AfterFunc(50*time.Millisecond, func() { send(tr.hwnd, uintptr(tr.taskbarMade), 0, 0) })
	if !tr.wait() {
		t.Fatal("no icon and no window")
	}
}

func TestTrayStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, quits := newTestTray(t, ctx)
	within(t, tr, cancel)
	time.AfterFunc(50*time.Millisecond, cancel)
	if tr.wait() {
		t.Error("opened a window while CrayonKat stops")
	}
	if tr.stays() {
		t.Error("stays while CrayonKat stops")
	}
	// The setup closes programs like this.
	send(tr.hwnd, msgClose, 0, 0)
	if *quits != 1 {
		t.Errorf("quit %d times", *quits)
	}
}

// Without the icon nobody could stop CrayonKat, so the window comes back.
func TestTraySwitchedOff(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, _ := newTestTray(t, ctx)
	within(t, tr, cancel)
	time.AfterFunc(50*time.Millisecond, func() {
		if err := tr.keep.SetOn(false); err != nil {
			t.Error(err)
		}
	})
	if !tr.wait() {
		t.Error("the window didn't come back")
	}
	if tr.icon || tr.stays() {
		t.Error("the icon is still there")
	}
}

// testPage is a window that ends the message loop when it's closed, like the one
// of go-webview2.
func testPage(t *testing.T) uintptr {
	t.Helper()
	name := windows.StringToUTF16Ptr("CrayonKatTestPage")
	class := windowClassEx{proc: testPageProc, name: name}
	class.size = uint32(unsafe.Sizeof(class))
	_, _, _ = user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 100, 100, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _, _ = user32.NewProc("DestroyWindow").Call(hwnd)
		quitWaiting() // Not for the next test on this thread.
	})
	return hwnd
}

// quitWaiting empties the message queue and says if a WM_QUIT was in it.
// Windows keeps that one back until nothing else is waiting.
func quitWaiting() (found bool) {
	const quit, remove = 0x0012, 1
	for {
		var m [8]uint64 // Bigger than a MSG. The second field is the message.
		got, _, _ := user32.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, remove)
		if got == 0 {
			return found
		}
		found = found || uint32(m[1]) == quit
	}
}

var testPageProc = windows.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
	if msg == msgDestroy {
		_, _, _ = user32.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	r, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, w, l)
	return r
})

func isWindow(hwnd uintptr) bool {
	yes, _, _ := user32.NewProc("IsWindow").Call(hwnd)
	return yes != 0
}

// go-webview2 can't be stopped while it starts. The half-started browser would
// stay behind, or crash CrayonKat.
func TestTrayCloseWhileStarting(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, quits := newTestTray(t, ctx)
	within(t, tr, cancel)

	page := testPage(t)
	tr.watch(page)
	send(page, msgClose, 0, 0)
	if !isWindow(page) || isVisible(page) {
		t.Fatal("want it hidden, not closed yet")
	}
	tr.started(func(bool) {})
	post(tr.hwnd, msgOpen, 0, 0) // Handled after the close, so it needs a new window.
	if !tr.wait() {
		t.Fatal("didn't open again")
	}
	if isWindow(page) {
		t.Error("still there after the start")
	}

	// Opened again before it was ready, so it stays.
	page = testPage(t)
	tr.watch(page)
	send(page, msgClose, 0, 0)
	send(tr.hwnd, msgOpen, 0, 0)
	if !isVisible(page) {
		t.Error("the click didn't bring it back")
	}
	tr.started(func(bool) {})
	time.AfterFunc(100*time.Millisecond, cancel)
	tr.wait()
	if !isWindow(page) {
		t.Error("closed, although it was opened again")
	}

	// With no icon there's no way back, so X stops CrayonKat, ready or not.
	tr.removeIcon()
	page = testPage(t)
	tr.watch(page)
	send(page, msgClose, 0, 0)
	if *quits != 1 {
		t.Errorf("quit %d times", *quits)
	}
}

// A click that comes while the old window goes away has to open a new one.
func TestTrayClickRightAfterClose(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, _ := newTestTray(t, ctx)
	within(t, tr, cancel)
	page := testPage(t)
	tr.watch(page)
	tr.started(func(bool) {})
	send(page, msgClose, 0, 0)
	send(tr.hwnd, msgOpen, 0, 0)
	if !tr.stays() || !tr.wait() {
		t.Fatal("the click got lost")
	}
	// It's used up now. If the window can't be made, this must not go on forever.
	time.AfterFunc(100*time.Millisecond, cancel)
	if tr.wait() {
		t.Error("one click opened two windows")
	}
}

// A window that didn't work out must not end the next message loop. That can be
// the box that says why CrayonKat didn't start.
func TestTrayDrop(t *testing.T) {
	tr, _ := newTestTray(t, t.Context())
	for _, watched := range []bool{false, true} {
		page := testPage(t)
		if watched {
			tr.watch(page)
		}
		tr.drop(page)
		if isWindow(page) || tr.page != nil {
			t.Error("still there")
		}
		if quitWaiting() {
			t.Errorf("watched %t: it ends the next loop", watched)
		}
	}
}
