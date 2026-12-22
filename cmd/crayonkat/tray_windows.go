package main

import (
	"context"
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
	msgShowWindow = 0x0018
	msgLeftUp     = 0x0202
	msgRightUp    = 0x0205
	msgBalloon    = 0x0405     // NIN_BALLOONUSERCLICK: a click on the message.
	msgTray       = 0x8000 + 1 // Ours: something happened on the icon. go-webview2 uses 0x8000.
	msgSetting    = 0x8000 + 2 // Ours: the setting changed.
)

// What ShowWindow takes.
const (
	showHide    = 0
	showIt      = 5
	showRestore = 9
)

// desk is the window together with its icon next to the clock. Everything in
// here runs on the window's thread.
type desk struct {
	ctx  context.Context
	hwnd uintptr
	keep *background
	quit func()          // Stops CrayonKat, like Ctrl+C.
	away func(away bool) // Nobody can see the page, or can again.

	old         uintptr // What handled the messages before. It still gets nearly all of them.
	taskbarMade uint32  // Sent when the taskbar starts again or the display scaling changes.
	icon        bool    // It's next to the clock.
	hidden      bool
	minimized   bool
	isAway      bool
}

// newDesk takes over the window's messages. It must run on its thread.
func newDesk(ctx context.Context, hwnd uintptr, keep *background, quit func(), away func(bool)) *desk {
	d := &desk{ctx: ctx, hwnd: hwnd, keep: keep, quit: quit, away: away, minimized: isMinimized(hwnd)}
	d.isAway = d.minimized
	name := windows.StringToUTF16Ptr("TaskbarCreated")
	made, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(name)))
	d.taskbarMade = uint32(made)
	darkMenus()
	const windowProc = ^uintptr(3) // GWLP_WNDPROC, which is -4.
	d.old, _, _ = user32.NewProc("SetWindowLongPtrW").Call(hwnd, windowProc, windows.NewCallback(d.message))
	d.matchSetting()
	// The switch is clicked on a page, so that comes from another thread.
	keep.onChange(func() { _, _, _ = user32.NewProc("PostMessageW").Call(hwnd, msgSetting, 0, 0) })
	return d
}

func (d *desk) message(hwnd, msg, w, l uintptr) uintptr {
	switch msg {
	case msgClose:
		if d.hideInstead() {
			return 0
		}
	case msgTray:
		switch l {
		case msgLeftUp, msgBalloon:
			showWindow(hwnd)
		case msgRightUp:
			d.menu()
		}
		return 0
	case msgSetting, uintptr(d.taskbarMade):
		if msg != msgSetting {
			// After a restart of the taskbar the icon is gone, after a new
			// scaling it's still there and adding it again would fail. Taking
			// it off first works for both.
			d.notify(iconDelete, notifyIcon{})
			d.icon = false
		}
		d.matchSetting()
		return 0
	case msgEndSession:
		if w != 0 {
			d.sessionEnds()
		}
	case msgDestroy:
		d.removeIcon()
	}
	r, _, _ := user32.NewProc("CallWindowProcW").Call(d.old, hwnd, msg, w, l)
	switch msg {
	case msgSize:
		const minimized = 1 // SIZE_MINIMIZED
		d.minimized = w == minimized
		d.tell()
	case msgShowWindow:
		d.hidden = w == 0
		d.tell()
	}
	return r
}

// tell lets the page rest while nobody can see it.
func (d *desk) tell() {
	if away := d.hidden || d.minimized; away != d.isAway {
		d.isAway = away
		d.away(away)
	}
}

// hideInstead hides a window that was closed, and says if it did. Without an
// icon there would be no way back to it, so then it really closes. The same
// when CrayonKat is stopping, like for an update.
func (d *desk) hideInstead() bool {
	if d.ctx.Err() != nil || !d.keep.On() {
		return false
	}
	d.addIcon()
	if !d.icon {
		return false
	}
	_, _, _ = user32.NewProc("ShowWindow").Call(d.hwnd, showHide)
	if d.keep.firstTime() {
		d.balloon("CrayonKat is still running", "Monitoring your network in the background. Right-click the tray icon to quit.")
	}
	return true
}

// matchSetting adds or takes off the icon. The setting is changed in the
// window or in a browser. A hidden window comes back when there's no icon, or
// CrayonKat would run where nobody can stop it.
func (d *desk) matchSetting() {
	keep := d.keep.On()
	if keep {
		d.addIcon()
		// A taskbar that's just starting can be too busy to answer.
		for try := 0; !d.icon && d.hidden && try < 4; try++ {
			time.Sleep(500 * time.Millisecond)
			d.addIcon()
		}
	}
	if d.hidden && (!keep || !d.icon) {
		showWindow(d.hwnd)
	}
	if !keep {
		d.removeIcon()
	}
}

// sessionEnds is called when the computer shuts down or the user signs out.
// Windows ends the program as soon as this returns, so it waits for the history
// to be saved. The program ends by itself when that's done. Windows allows 5
// seconds before it says that CrayonKat is holding things up.
func (d *desk) sessionEnds() {
	d.quit()
	time.Sleep(4500 * time.Millisecond)
}

// menu is what a right-click on the icon opens.
func (d *desk) menu() {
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
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(d.hwnd)
	choice, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, rightAlign|bottomAlign|returnChoice|rightButton,
		uintptr(at.x), uintptr(at.y), 0, d.hwnd, 0)
	_, _, _ = user32.NewProc("PostMessageW").Call(d.hwnd, 0, 0, 0)
	switch choice {
	case open:
		showWindow(d.hwnd)
	case quit:
		// Saving the history can take some seconds. Gone at once feels right.
		_, _, _ = user32.NewProc("ShowWindow").Call(d.hwnd, showHide)
		d.removeIcon()
		d.quit()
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

func (d *desk) notify(do uintptr, n notifyIcon) bool {
	n.size, n.hwnd, n.id = uint32(unsafe.Sizeof(n)), d.hwnd, iconID
	ok, _, _ := shell32.NewProc("Shell_NotifyIconW").Call(do, uintptr(unsafe.Pointer(&n)))
	return ok != 0
}

func (d *desk) addIcon() {
	if d.icon {
		return
	}
	n := notifyIcon{flags: hasMessage | hasIcon | hasTip, callback: msgTray, icon: smallIcon()}
	copy(n.tip[:len(n.tip)-1], windows.StringToUTF16(windowTitle))
	if d.icon = d.notify(iconAdd, n); !d.icon {
		slog.Warn("no icon next to the clock, so closing the window stops CrayonKat")
	}
}

func (d *desk) removeIcon() {
	if d.icon {
		d.notify(iconDelete, notifyIcon{})
		d.icon = false
	}
}

func (d *desk) balloon(title, text string) {
	n := notifyIcon{flags: hasInfo}
	copy(n.infoTitle[:len(n.infoTitle)-1], windows.StringToUTF16(title))
	copy(n.info[:len(n.info)-1], windows.StringToUTF16(text))
	d.notify(iconModify, n)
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
