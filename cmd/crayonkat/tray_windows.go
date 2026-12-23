package main

import (
	"context"
	"fmt"
	"log/slog"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var shell32 = windows.NewLazySystemDLL("shell32.dll")

// Messages Windows sends to the window, from winuser.h.
const (
	msgDestroy    = 0x0002
	msgSize       = 0x0005
	msgClose      = 0x0010
	msgEndSession = 0x0016
	msgLeftUp     = 0x0202
	msgRightUp    = 0x0205
	msgBalloon    = 0x0405     // NIN_BALLOONUSERCLICK: a click on the message.
	msgTray       = 0x8000 + 1 // Ours: something happened on the icon. go-webview2 uses 0x8000.
	msgSetting    = 0x8000 + 2 // Ours: the setting changed.
	msgOpen       = 0x8000 + 3 // Ours: show the window. A second start sends it.
	msgPlace      = 0x8000 + 4 // Ours: put the new window where the last one was.
)

// What ShowWindow takes.
const (
	showHide    = 0
	showIt      = 5
	showRestore = 9
)

const trayClass = "CrayonKatTray"

// tray is the icon next to the clock, with a small window of its own that nobody
// sees. Windows sends the clicks there. It stays when the real window is closed,
// because that one brings a whole browser along: about 200 MB, also while it's
// hidden. Everything in here runs on the thread that made it.
type tray struct {
	ctx  context.Context
	hwnd uintptr
	keep *background
	quit func() // Stops CrayonKat, like Ctrl+C.
	show func(do uintptr, n notifyIcon) bool

	taskbarMade uint32 // Sent when the taskbar starts again or the display scaling changes.
	icon        bool   // It's next to the clock.
	waiting     bool   // Only the icon is left.
	open        bool   // The window should come back.
	page        *pageWindow
	place       *placement // Of the last window.
}

// theTray gets the messages. There's one for each program. Windows calls the
// same function for all of them, because Go can only make about 2000 of those
// and never frees one.
var (
	theTray  *tray
	trayProc = windows.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
		if theTray != nil {
			if theTray.message(hwnd, msg, w, l) {
				return 0
			}
		}
		r, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, w, l)
		return r
	})
)

// windowClassEx is WNDCLASSEXW.
type windowClassEx struct {
	size, style                        uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}

func newTray(ctx context.Context, keep *background, quit func(), show func(uintptr, notifyIcon) bool) (*tray, error) {
	self, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	name := windows.StringToUTF16Ptr(trayClass)
	class := windowClassEx{proc: trayProc, instance: self, name: name}
	class.size = uint32(unsafe.Sizeof(class))
	// Fails if it's there already, and then making the window works anyway.
	_, _, _ = user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	const toolWindow = 0x80 // WS_EX_TOOLWINDOW: not in Alt+Tab.
	// A normal window that's never shown. One only for messages wouldn't hear
	// that the taskbar is new or the computer shuts down.
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(toolWindow, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(windowTitle))), 0, 0, 0, 0, 0, 0, 0, self, 0)
	if hwnd == 0 {
		return nil, fmt.Errorf("make the tray icon's window: %w", err)
	}
	t := &tray{ctx: ctx, hwnd: hwnd, keep: keep, quit: quit, show: show}
	made, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	t.taskbarMade = uint32(made)
	theTray = t
	darkMenus()
	t.matchSetting()
	// The switch is clicked on a page, so that comes from another thread.
	keep.onChange(func() { post(hwnd, msgSetting, 0, 0) })
	return t, nil
}

// Close takes the icon away.
func (t *tray) Close() {
	t.keep.onChange(func() {})
	t.removeIcon()
	theTray = nil
	_, _, _ = user32.NewProc("DestroyWindow").Call(t.hwnd)
}

func post(hwnd, msg, w, l uintptr) { _, _, _ = user32.NewProc("PostMessageW").Call(hwnd, msg, w, l) }
func send(hwnd, msg, w, l uintptr) { _, _, _ = user32.NewProc("SendMessageW").Call(hwnd, msg, w, l) }

// message says if it dealt with one.
func (t *tray) message(hwnd, msg, w, l uintptr) bool {
	switch msg {
	case msgTray:
		switch l {
		case msgLeftUp, msgBalloon:
			t.openPage()
		case msgRightUp:
			t.menu()
		}
	case msgOpen:
		t.openPage()
	case msgPlace:
		t.putBack()
	case msgSetting, uintptr(t.taskbarMade):
		if msg != msgSetting {
			// After a restart of the taskbar the icon is gone, after a new
			// scaling it's still there and adding it again would fail. Taking
			// it off first works for both.
			t.show(iconDelete, t.about(notifyIcon{}))
			t.icon = false
		}
		t.matchSetting()
	case msgClose:
		t.quit()
	case msgEndSession:
		if w == 0 {
			return false
		}
		t.sessionEnds()
	default:
		return false
	}
	return true
}

// stays is true if CrayonKat goes on after the window was closed. Without an icon
// there would be no way back to it. The same when CrayonKat is stopping, like
// for an update.
func (t *tray) stays() bool {
	if t.ctx.Err() != nil || !t.keep.On() {
		return false
	}
	t.addIcon()
	return t.icon
}

// openPage shows the window, or has wait return for a new one.
func (t *tray) openPage() {
	if t.page != nil {
		t.page.closing = false
		showWindow(t.page.hwnd)
		return
	}
	t.openNew()
}

// openNew has wait return. The taskbar sends its messages, and those are
// handled inside of GetMessage, which goes on waiting. It only returns for one
// that's posted, so an empty one follows.
func (t *tray) openNew() {
	t.open = true
	post(t.hwnd, 0, 0, 0)
}

// wait returns once the window should open again, or false if CrayonKat stops.
// A click can come before it, while the last window goes away.
func (t *tray) wait() bool {
	t.waiting = true
	defer func() { t.open, t.waiting = false, false }()
	// Any posted message wakes it up.
	defer context.AfterFunc(t.ctx, func() { post(t.hwnd, 0, 0, 0) })()
	if t.keep.On() != t.icon { // It changed just now.
		t.matchSetting()
	}
	var m struct {
		hwnd    uintptr
		message uint32
		w, l    uintptr
		time    uint32
		x, y    int32
		_       uint32
	}
	for !t.open && t.ctx.Err() == nil {
		got, _, _ := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(got) == -1 {
			return false // Can't happen with these arguments. Never spin, though.
		}
		_, _, _ = user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	return t.ctx.Err() == nil
}

// matchSetting adds or takes off the icon. The setting is changed in the
// window or in a browser. A closed window comes back when there's no icon, or
// CrayonKat would run where nobody can stop it.
func (t *tray) matchSetting() {
	keep := t.keep.On()
	if keep {
		t.addIcon()
		// A taskbar that's just starting can be too busy to answer.
		for try := 0; !t.icon && t.waiting && try < 4; try++ {
			time.Sleep(500 * time.Millisecond)
			t.addIcon()
		}
	} else {
		t.removeIcon()
	}
	if !t.icon && t.waiting {
		t.openNew()
	}
}

// sessionEnds is called when the computer shuts down or the user signs out.
// Windows ends the program as soon as this returns, so it waits for the history
// to be saved. The program ends by itself when that's done. Windows allows 5
// seconds before it says that CrayonKat is holding things up.
func (t *tray) sessionEnds() {
	t.quit()
	time.Sleep(4500 * time.Millisecond)
}

// menu is what a right-click on the icon opens.
func (t *tray) menu() {
	const (
		text, grayLine                    = 0x0000, 0x0800 // MF_STRING, MF_SEPARATOR
		rightAlign, bottomAlign           = 0x0008, 0x0020
		returnChoice, rightButton         = 0x0100, 0x0002
		open, quit                uintptr = 1, 2
	)
	menu, _, _ := user32.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer func() { _, _, _ = user32.NewProc("DestroyMenu").Call(menu) }()
	add := func(flags, id uintptr, label string) {
		_, _, _ = user32.NewProc("AppendMenuW").Call(menu, flags, id, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(label))))
	}
	add(text, open, "Open CrayonKat")
	add(grayLine, 0, "")
	add(text, quit, "Quit")

	var at struct{ x, y int32 }
	_, _, _ = user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&at)))
	// Without these two calls the menu stays open when people click elsewhere.
	// Microsoft's page for TrackPopupMenu says to do it like this.
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(t.hwnd)
	choice, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, rightAlign|bottomAlign|returnChoice|rightButton,
		uintptr(at.x), uintptr(at.y), 0, t.hwnd, 0)
	_, _, _ = user32.NewProc("PostMessageW").Call(t.hwnd, 0, 0, 0)
	switch choice {
	case open:
		t.openPage()
	case quit:
		// Saving the history can take some seconds. Gone at once feels right.
		if t.page != nil {
			_, _, _ = user32.NewProc("ShowWindow").Call(t.page.hwnd, showHide)
		}
		t.removeIcon()
		t.quit()
	}
}

// darkMenus makes the menus of this program dark, whatever Windows uses.
// Windows has no official call for it, so programs like Chrome and Notepad++
// use this one, which only has a number. It's in Windows 10 since version
// 1903. Before that the number belonged to something else, so the menu stays
// light there, and also if a later Windows takes the call away.
func darkMenus() {
	const (
		version1903 = 18362
		setMode     = 135 // SetPreferredAppMode in uxtheme.dll
		forceDark   = 2
	)
	if windows.RtlGetVersion().BuildNumber < version1903 {
		return
	}
	theme := windows.NewLazySystemDLL("uxtheme.dll")
	if theme.Load() != nil {
		return
	}
	proc, err := windows.GetProcAddressByOrdinal(windows.Handle(theme.Handle()), setMode)
	if err != nil {
		slog.Warn("no dark menu", "err", err)
		return
	}
	_, _, _ = syscall.SyscallN(proc, forceDark)
}

// notifyIcon is NOTIFYICONDATAW.
type notifyIcon struct {
	size             uint32
	hwnd             uintptr
	id               uint32
	flags            uint32
	callback         uint32
	icon             uintptr
	tip              [128]uint16
	state, stateMask uint32
	info             [256]uint16
	version          uint32
	infoTitle        [64]uint16
	infoFlags        uint32
	guid             windows.GUID
	balloonIcon      uintptr
}

// What to do with the icon, and which fields are filled, from shellapi.h.
const (
	iconAdd, iconModify, iconDelete             = 0, 1, 2
	hasMessage, hasIcon, hasTip, hasInfo uint32 = 0x01, 0x02, 0x04, 0x10
)

// about fills in which icon it is.
func (t *tray) about(n notifyIcon) notifyIcon {
	n.size, n.hwnd, n.id = uint32(unsafe.Sizeof(n)), t.hwnd, iconID
	return n
}

// notify hands it to Windows.
func notify(do uintptr, n notifyIcon) bool {
	ok, _, _ := shell32.NewProc("Shell_NotifyIconW").Call(do, uintptr(unsafe.Pointer(&n)))
	return ok != 0
}

func (t *tray) addIcon() {
	if t.icon {
		return
	}
	n := notifyIcon{flags: hasMessage | hasIcon | hasTip, callback: msgTray, icon: smallIcon()}
	copy(n.tip[:len(n.tip)-1], windows.StringToUTF16(windowTitle))
	if t.icon = t.show(iconAdd, t.about(n)); !t.icon {
		slog.Warn("no icon next to the clock, so closing the window stops CrayonKat")
	}
}

func (t *tray) removeIcon() {
	if t.icon {
		t.show(iconDelete, t.about(notifyIcon{}))
		t.icon = false
	}
}

func (t *tray) balloon(title, text string) {
	n := notifyIcon{flags: hasInfo}
	copy(n.infoTitle[:len(n.infoTitle)-1], windows.StringToUTF16(title))
	copy(n.info[:len(n.info)-1], windows.StringToUTF16(text))
	t.show(iconModify, t.about(n))
}

// smallIcon is the program's own icon in the size of the ones next to the
// clock. A build without it gets the usual one of Windows.
func smallIcon() uintptr {
	const (
		image         = 1      // IMAGE_ICON
		width, height = 49, 50 // SM_CXSMICON, SM_CYSMICON
		shared        = 0x8000
		usual         = 32512 // IDI_APPLICATION
	)
	self, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	metric := user32.NewProc("GetSystemMetrics")
	w, _, _ := metric.Call(width)
	h, _, _ := metric.Call(height)
	load := user32.NewProc("LoadImageW")
	icon, _, _ := load.Call(self, iconID, image, w, h, shared)
	if icon == 0 {
		icon, _, _ = load.Call(0, usual, image, w, h, shared)
	}
	return icon
}

// showWindow brings a window to the front, also a hidden or minimized one.
func showWindow(hwnd uintptr) {
	how := uintptr(showIt)
	if isMinimized(hwnd) {
		how = showRestore
	}
	_, _, _ = user32.NewProc("ShowWindow").Call(hwnd, how)
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(hwnd)
}

// placement is WINDOWPLACEMENT: where a window is, and where it goes when it's
// no longer maximized.
type placement struct {
	size, flags, show uint32
	points            [4]int32
	normal            [4]int32
}

// pageWindow is the window with the page, while it's open.
type pageWindow struct {
	hwnd      uintptr
	old       uintptr // What handles its messages. It still gets all of them.
	away      func(bool)
	ready     bool // WebView2 has started.
	closing   bool // Closed before that.
	minimized bool
}

var pageProc = windows.NewCallback(func(hwnd, msg, w, l uintptr) uintptr {
	t := theTray
	if t == nil || t.page == nil || t.page.hwnd != hwnd {
		r, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, w, l)
		return r
	}
	p := t.page
	switch msg {
	case msgClose:
		if isVisible(hwnd) {
			t.notePlace(hwnd)
		}
		if !p.ready {
			// go-webview2 can't be stopped halfway: the browser would stay
			// behind. So it's only out of sight until started closes it.
			p.closing = true
			_, _, _ = user32.NewProc("ShowWindow").Call(hwnd, showHide)
			if !t.keep.On() || !t.icon {
				t.quit()
			}
			return 0
		}
	case msgDestroy:
		t.page = nil
	}
	r, _, _ := user32.NewProc("CallWindowProcW").Call(p.old, hwnd, msg, w, l)
	const minimized = 1 // SIZE_MINIMIZED
	if now := w == minimized; msg == msgSize && now != p.minimized {
		p.minimized = now
		if p.ready {
			p.away(now) // Nobody can see the page, or can again.
		}
	}
	return r
})

const windowProc = ^uintptr(3) // GWLP_WNDPROC, which is -4.

// watch takes over the messages of a new window, while WebView2 still starts.
func (t *tray) watch(hwnd uintptr) {
	p := &pageWindow{hwnd: hwnd, minimized: isMinimized(hwnd)}
	p.old, _, _ = user32.NewProc("GetWindowLongPtrW").Call(hwnd, windowProc)
	t.page = p
	t.open = false // Here it is.
	_, _, _ = user32.NewProc("SetWindowLongPtrW").Call(hwnd, windowProc, pageProc)
}

// drop takes away a window in which WebView2 didn't start. go-webview2 would
// end the message loop with it, and that would close the box that says why. So it
// doesn't hear about it.
func (t *tray) drop(hwnd uintptr) {
	t.page = nil
	_, _, _ = user32.NewProc("SetWindowLongPtrW").Call(hwnd, windowProc, pageProc)
	_, _, _ = user32.NewProc("DestroyWindow").Call(hwnd)
}

// started is called once WebView2 runs in the window.
func (t *tray) started(away func(bool)) {
	t.page.away, t.page.ready = away, true
	if t.page.closing {
		post(t.page.hwnd, msgClose, 0, 0)
	}
}

func (t *tray) notePlace(hwnd uintptr) {
	var p placement
	p.size = uint32(unsafe.Sizeof(p))
	if ok, _, _ := user32.NewProc("GetWindowPlacement").Call(hwnd, uintptr(unsafe.Pointer(&p))); ok != 0 {
		t.place = &p
	}
}

// putBack watches a new window and moves it to where the last one was. It's
// asked for before the window is made, so it runs in the first moment, before
// anybody can click there and before there's anything to see in it.
func (t *tray) putBack() {
	hwnd := ownWindow()
	if hwnd == 0 || t.page != nil {
		return
	}
	t.watch(hwnd)
	if t.place != nil {
		p := *t.place
		const normal, minimized = 1, 2 // SW_SHOWNORMAL, SW_SHOWMINIMIZED
		if p.show == minimized {
			p.show = normal
		}
		_, _, _ = user32.NewProc("SetWindowPlacement").Call(hwnd, uintptr(unsafe.Pointer(&p)))
	}
	// Or it can open behind the window that's in use.
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(hwnd)
}
