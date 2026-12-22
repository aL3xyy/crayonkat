package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

// openWindow shows the page in a window of its own and returns once that's
// closed, or ctx ends. The page is drawn by WebView2, the part of Edge that
// comes with Windows 11 and most of Windows 10. data is the folder where that
// keeps its cache and the page's settings. ready is called once it's open.
func openWindow(ctx context.Context, page, data string, ready func()) (err error) {
	// Windows sends the clicks to the thread that opened the window. It's never
	// unlocked, so no other goroutine ends up there.
	runtime.LockOSThread()

	// Checked first, because go-webview2 leaves an empty window behind.
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		slog.Warn("no WebView2, using the browser", "err", err)
		if err := openBrowser(page); err != nil {
			return err
		}
		ready()
		// Something has to be there to close, or CrayonKat would keep running
		// where nobody sees it.
		message("CrayonKat is open in your browser, at "+page+
			"\n\nIt runs until you press OK here."+
			"\n\nTo get a window instead, install the WebView2 Runtime from Microsoft.", windows.MB_ICONINFORMATION)
		return nil
	}

	// WebView2 would make the folder too, but when it can't, it shows a box of
	// its own and waits.
	if err := os.MkdirAll(data, 0o700); err != nil {
		return fmt.Errorf("window: %w", err)
	}

	// Without a WebView2 that's ready, go-webview2 crashes on a nil pointer.
	// Either the window was closed in that first moment, which is fine, or
	// it's still there and WebView2 didn't start.
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		slog.Warn("window crashed", "err", r)
		if findWindow() != 0 {
			err = errors.New("WebView2, the part of Windows that draws the window, didn't start. " +
				"Restarting the computer may help, or installing the WebView2 Runtime from Microsoft again")
		}
	}()
	width, height := windowSize()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  data,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: windowTitle, Width: width, Height: height, IconId: iconID, Center: true,
		},
	})
	if w == nil {
		return fmt.Errorf("window: WebView2 didn't start")
	}
	hwnd := uintptr(w.Window())
	if err := w.Bind("crayonkatOpen", openLink); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if err := w.Bind("crayonkatDark", func(dark bool) { darkTitleBar(hwnd, dark) }); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	if err := w.Bind("crayonkatMinimized", func() bool { return isMinimized(hwnd) }); err != nil {
		return fmt.Errorf("window: %w", err)
	}
	w.Init(windowScript)
	onMinimize(hwnd, func(away bool) { w.Eval(fmt.Sprintf("crayonkatAway(%t)", away)) })
	w.Navigate(page)
	ready()
	// Destroy only sends a message to the window, so it works from here.
	defer context.AfterFunc(ctx, w.Destroy)()
	w.Run()
	return nil
}

// windowScript runs in every page before its own scripts. Links to other sites
// open in the real browser, where people have their logins and an address bar.
// Everything else stays in this one window. The title bar follows the theme of
// the page. And WebView2 doesn't notice when the window is minimized, so
// document.hidden gets its answer from here. The pages stop asking for new
// numbers then.
const windowScript = `
(function(){
  function link(e){
    var a=e.target.closest&&e.target.closest("a[href]");
    if(!a||e.button>1)return;
    if(a.origin!==location.origin){e.preventDefault();crayonkatOpen(a.href);return;}
    if(e.button===1||e.ctrlKey||e.shiftKey||a.target==="_blank"){e.preventDefault();location.href=a.href;}
  }
  addEventListener("click",link,true);
  addEventListener("auxclick",link,true);
  var away=false;
  Object.defineProperty(document,"hidden",{get:function(){return away}});
  window.crayonkatAway=function(now){away=now;document.dispatchEvent(new Event("visibilitychange"))};
  // It can already be minimized when a page opens.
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

func isMinimized(hwnd uintptr) bool {
	yes, _, _ := user32.NewProc("IsIconic").Call(hwnd)
	return yes != 0
}

// onMinimize calls fn when the window gets minimized, and when it's back. It
// must run on the window's thread, and so does fn.
func onMinimize(hwnd uintptr, fn func(away bool)) {
	const (
		windowProc = ^uintptr(3) // GWLP_WNDPROC, which is -4.
		sizeMsg    = 5           // WM_SIZE
		minimized  = 1           // SIZE_MINIMIZED
	)
	var old uintptr // What handled the messages before. It still gets all of them.
	away := isMinimized(hwnd)
	proc := windows.NewCallback(func(h, msg, w, l uintptr) uintptr {
		r, _, _ := user32.NewProc("CallWindowProcW").Call(old, h, msg, w, l)
		if msg == sizeMsg && (w == minimized) != away {
			away = !away
			fn(away)
		}
		return r
	})
	old, _, _ = user32.NewProc("SetWindowLongPtrW").Call(hwnd, windowProc, proc)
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

// showRunning brings the window of the CrayonKat that's already running to the
// front. If that one has no window, its page opens in the browser.
func showRunning(url string) error {
	hwnd := findWindow()
	if hwnd == 0 {
		return openBrowser(url)
	}
	if isMinimized(hwnd) {
		const restore = 9 // SW_RESTORE
		_, _, _ = user32.NewProc("ShowWindow").Call(hwnd, restore)
	}
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(hwnd)
	return nil
}
