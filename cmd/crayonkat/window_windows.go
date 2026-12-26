package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	windowTitle = "CrayonKat"
	windowClass = "webview" // Picked by go-webview2.
	iconID      = 1         // From winres/winres.json.
)

// hasWindow says if openWindow can draw a window, and not only use the browser.
func hasWindow() bool {
	v, err := webviewloader.GetInstalledVersion()
	return err == nil && v != ""
}

// openWindow shows the page in a window of its own and returns once that's
// closed, or ctx ends. With keep on, only the icon next to the clock stays, and
// a click there makes a new window or calls quit. Its menu has the switches of
// menu. The page is drawn by WebView2,
// the part of Edge that comes with Windows 11 and most of Windows 10. data is
// the folder where that keeps its cache and the page's settings. ready is called
// once it's open.
func openWindow(ctx context.Context, page, data string, ready func(), keep *background, quit func(), menu features) error {
	// Windows sends the clicks to the thread that opened the window. It's never
	// unlocked, so no other goroutine ends up there.
	runtime.LockOSThread()

	// Checked first, because go-webview2 leaves an empty window behind.
	if !hasWindow() {
		slog.Warn("no WebView2, using the browser")
		if err := openBrowser(page); err != nil {
			return err
		}
		ready()
		// Something has to be there to close, or CrayonKat would keep running
		// where nobody sees it.
		message("CrayonKat is open in your browser, at "+page+
			"\n\nCrayonKat stops when you press OK."+
			"\n\nTo get a window instead, install the WebView2 Runtime from Microsoft.", windows.MB_ICONINFORMATION)
		return nil
	}

	// WebView2 would make the folder too, but when it can't, it shows a box of
	// its own and waits.
	if err := os.MkdirAll(data, 0o700); err != nil {
		return fmt.Errorf("window: %w", err)
	}

	t, err := newTray(ctx, keep, quit, notify)
	if err != nil {
		return err
	}
	defer t.Close()
	t.features = menu
	last := page // Where the window was closed.
	if err := showPage(ctx, t, data, &last, ready); err != nil {
		return err
	}
	for t.stays() {
		if keep.firstTime() {
			t.balloon("CrayonKat is still running", "It keeps monitoring in the background. To quit, right-click its icon next to the clock.")
		}
		if !t.wait() {
			return nil
		}
		if err := showPage(ctx, t, data, &last, func() {}); err != nil {
			// It worked before, so CrayonKat goes on and the browser has to do.
			slog.Error("open the window again, using the browser", "err", err)
			if err := openBrowser(t.startAt(page)); err != nil {
				return err
			}
		}
	}
	return nil
}

// showPage makes the window and returns once it's closed. Its memory is free
// again then. last is the page it starts with, and then the one it was closed on.
func showPage(ctx context.Context, t *tray, data string, last *string, ready func()) (err error) {
	// Without a WebView2 that's ready, go-webview2 crashes on a nil pointer.
	// The tray holds back an X in that moment, so then WebView2 didn't start.
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		slog.Warn("window crashed", "err", r)
		t.page = nil
		if hwnd := ownWindow(); hwnd != 0 {
			t.drop(hwnd)
			err = errors.New("WebView2, the part of Windows that draws the window, didn't start. " +
				"Restarting the computer may help, or installing the WebView2 Runtime from Microsoft again")
		}
	}()
	width, height := windowSize()
	post(t.hwnd, msgPlace, 0, 0)
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  data,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: windowTitle, Width: width, Height: height, IconId: iconID, Center: true,
		},
	})
	if w == nil {
		// The empty window is there already.
		t.page = nil
		if hwnd := ownWindow(); hwnd != 0 {
			t.drop(hwnd)
		}
		return fmt.Errorf("window: WebView2 didn't start")
	}
	hwnd := uintptr(w.Window())
	if t.page == nil {
		t.watch(hwnd)
	}
	if err := w.Bind("crayonkatOpen", openLink); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if err := w.Bind("crayonkatDark", func(dark bool) { darkTitleBar(hwnd, dark) }); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if err := w.Bind("crayonkatMinimized", func() bool { return isMinimized(hwnd) || !isVisible(hwnd) }); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if err := w.Bind("crayonkatActive", func() bool { return isActive(hwnd) }); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	home := *last
	if err := w.Bind("crayonkatAt", func(url string) {
		if sameSite(url, home) {
			*last = url
		}
	}); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	// After the Binds. They run in this order in the page, and the script uses them.
	w.Init(windowScript)
	t.page.eval = w.Eval
	t.started(func(away bool) { w.Eval(fmt.Sprintf("crayonkatAway(%t)", away)) })
	t.page.front = func(now bool) { w.Eval(fmt.Sprintf("crayonkatFront(%t)", now)) }
	w.Navigate(t.startAt(home))
	ready()
	// Destroy only sends a message to the window, so it works from here.
	defer context.AfterFunc(ctx, w.Destroy)()
	w.Run()
	return nil
}

// windowScript runs in every page before its own scripts. Links to other sites
// open in the real browser, where people have their logins and an address bar.
// So does a page of ours without a menu (data-browser): this window has no way back.
// Everything else stays in this one window. The title bar follows the theme of
// the page. And WebView2 doesn't notice when the window is minimized or hidden, so
// document.hidden gets its answer from here. The pages stop asking for new
// numbers then.
const windowScript = `
(function(){
  function link(e){
    var a=e.target.closest&&e.target.closest("a[href]");
    if(!a||e.button>1)return;
    if(a.origin!==location.origin||a.hasAttribute("data-browser")){e.preventDefault();crayonkatOpen(a.href);return;}
    if(e.button===1||e.ctrlKey||e.shiftKey||a.target==="_blank"){e.preventDefault();location.href=a.href;}
  }
  addEventListener("click",link,true);
  addEventListener("auxclick",link,true);
  var away=false;
  Object.defineProperty(document,"hidden",{get:function(){return away}});
  window.crayonkatAway=function(now){away=now;document.dispatchEvent(new Event("visibilitychange"))};
  // In front or behind another window, for the loops in base.html. The focus
  // doesn't say it: a click on the title bar takes that away from the page.
  var front=true;
  window.crayonkatFront=function(now){front=now};
  window.crayonkatInFront=function(){return front};
  crayonkatActive().then(crayonkatFront);
  // It can already be minimized when a page opens.
  crayonkatAt(location.href);
  crayonkatMinimized().then(function(now){if(now)crayonkatAway(now)});
  var last;
  function theme(){
    var dark=getComputedStyle(document.documentElement).colorScheme;
    dark=dark==="dark"||dark!=="light"&&matchMedia("(prefers-color-scheme:dark)").matches;
    if(dark!==last)crayonkatDark(last=dark);
  }
  addEventListener("DOMContentLoaded",function(){
    theme();
    new MutationObserver(theme).observe(document.documentElement,{attributes:true});
    matchMedia("(prefers-color-scheme:dark)").addEventListener("change",theme);
  });
})();`

func isVisible(hwnd uintptr) bool {
	yes, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd)
	return yes != 0
}

func isActive(hwnd uintptr) bool {
	front, _, _ := user32.NewProc("GetForegroundWindow").Call()
	return front == hwnd
}

func isMinimized(hwnd uintptr) bool {
	yes, _, _ := user32.NewProc("IsIconic").Call(hwnd)
	return yes != 0
}

// openLink opens a link of the page in the browser. Only websites: Windows
// would start a program for something like file:.
func openLink(url string) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return
	}
	if err := openBrowser(url); err != nil {
		slog.Warn("open the browser", "err", err)
	}
}

// windowSize fits the dashboard, at the screen's zoom level, without being
// bigger than the screen.
func windowSize() (width, height uint) {
	metric := func(i uintptr) uint {
		v, _, _ := user32.NewProc("GetSystemMetrics").Call(i)
		return uint(v)
	}
	dpi := uint(96)
	if p := user32.NewProc("GetDpiForSystem"); p.Find() == nil {
		v, _, _ := p.Call()
		dpi = uint(v)
	}
	screenWidth, screenHeight := metric(0), metric(1)
	return min(1200*dpi/96, screenWidth*9/10), min(820*dpi/96, screenHeight*9/10)
}

func darkTitleBar(hwnd uintptr, dark bool) {
	const useDarkMode = 20 // DWMWA_USE_IMMERSIVE_DARK_MODE
	var on int32
	if dark {
		on = 1
	}
	_, _, _ = dwmapi.NewProc("DwmSetWindowAttribute").Call(hwnd, useDarkMode, uintptr(unsafe.Pointer(&on)), unsafe.Sizeof(on))
}

// findWindow returns the CrayonKat window, also that of another process, or 0.
func findWindow() uintptr {
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(windowClass))),
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(windowTitle))))
	return hwnd
}

// ownWindow is findWindow only for the window of this process.
func ownWindow() uintptr {
	hwnd := findWindow()
	if hwnd == 0 || processOf(hwnd) != windows.GetCurrentProcessId() {
		return 0
	}
	return hwnd
}

func processOf(hwnd uintptr) uint32 {
	var id uint32
	_, _, _ = user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&id)))
	return id
}

func findTray() uintptr {
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(trayClass))), 0)
	return hwnd
}

// pageAt is another page on the same server.
func pageAt(page, path string) string {
	u, err := url.Parse(page)
	if err != nil {
		return page
	}
	return u.Scheme + "://" + u.Host + path
}

// sameSite says if two addresses are on the same server.
func sameSite(a, b string) bool {
	x, err := url.Parse(a)
	if err != nil {
		return false
	}
	y, err := url.Parse(b)
	return err == nil && x.Scheme == y.Scheme && x.Host == y.Host
}

// showRunning brings the window of the CrayonKat that's already running to the
// front, also when it was closed and only the icon is left. If that one has no
// window, its page opens in the browser.
func showRunning(url string) error {
	if hwnd := findTray(); hwnd != 0 {
		// Windows only lets the program in front hand that on.
		_, _, _ = user32.NewProc("AllowSetForegroundWindow").Call(uintptr(processOf(hwnd)))
		post(hwnd, msgOpen, 0, 0)
		return nil
	}
	hwnd := findWindow()
	if hwnd == 0 {
		return openBrowser(url)
	}
	showWindow(hwnd)
	return nil
}
