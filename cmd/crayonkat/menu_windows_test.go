package main

import (
	"context"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/aL3xyy/crayonkat/internal/status"
)

type fakeFeatures struct {
	items []status.QuickItem
	ran   chan string
}

func (f fakeFeatures) Menu() []status.QuickItem { return f.items }
func (f fakeFeatures) Run(_ context.Context, it status.QuickItem) status.Said {
	f.ran <- it.Label
	return status.Said{Title: it.Label + " is on", Text: "It works."}
}

// menuText is what Windows has for a command, also in a menu inside of it, and
// its state.
func menuText(menu, id uintptr) (string, uintptr) {
	var buf [128]uint16
	_, _, _ = user32.NewProc("GetMenuStringW").Call(menu, id, uintptr(unsafe.Pointer(&buf)), uintptr(len(buf)), 0)
	state, _, _ := user32.NewProc("GetMenuState").Call(menu, id, 0)
	return windows.UTF16ToString(buf[:]), state
}

func TestTrayMenu(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr, _ := newTestTray(t, ctx)
	within(t, tr, cancel)
	var said []string
	tr.show = func(do uintptr, n notifyIcon) bool {
		if n.flags&hasInfo != 0 {
			said = append(said, windows.UTF16ToString(n.infoTitle[:]))
			cancel()
		}
		return true
	}
	f := fakeFeatures{ran: make(chan string, 1), items: []status.QuickItem{
		{Label: "Status", Gray: true}, {Line: true},
		{Label: "DNS server", Items: []status.QuickItem{{Label: "Mum & Dad", On: true, Choice: true}, {Label: "Quad9", Choice: true}}},
		{Label: "Net Fusion", On: true},
		{Label: "Alerts…", Page: "/admin/alerts"},
	}}
	tr.features = f
	p := tr.fillMenu()
	defer func() { _, _, _ = user32.NewProc("DestroyMenu").Call(p.handle) }()
	for i, want := range []struct {
		text  string
		state uintptr
	}{{"Status", menuGray}, {"Mum && Dad", menuChecked}, {"Quad9", 0}, {"Net Fusion", menuChecked}, {"Alerts…", 0}} {
		text, state := menuText(p.handle, cmdFeature+uintptr(i))
		if text != want.text || state&(menuGray|menuChecked) != want.state {
			t.Errorf("%d: %q, state %#x, want %+v", i, text, state, want)
		}
	}
	if text, _ := menuText(p.handle, cmdQuit); text != "Quit" {
		t.Errorf("no way to quit: %q", text)
	}

	// One that has to be set up first opens its page.
	tr.choose(p, cmdFeature+4)
	if got := tr.wait() && tr.startAt("http://127.0.0.1:8080") == "http://127.0.0.1:8080/admin/alerts"; !got {
		t.Error("opens another page")
	}
	// Also while the window still starts, when it can't be told yet.
	page := testPage(t)
	tr.watch(page)
	tr.choose(p, cmdFeature+4)
	if got := tr.startAt("http://127.0.0.1:8080/admin"); got != "http://127.0.0.1:8080/admin/alerts" {
		t.Errorf("starts at %q", got)
	}
	if got := tr.startAt("http://127.0.0.1:8080/admin"); got != "http://127.0.0.1:8080/admin" {
		t.Errorf("then at %q", got)
	}
	var js []string
	tr.page.eval = func(s string) { js = append(js, s) }
	tr.choose(p, cmdFeature+4)
	if len(js) != 1 || js[0] != `location.href="/admin/alerts"` {
		t.Errorf("an open one runs %q", js)
	}
	tr.page = nil

	// Nothing for a click next to the menu, or one that doesn't exist.
	tr.choose(p, 0)
	tr.choose(p, cmdFeature+99)
	// The result shows up at the icon.
	tr.choose(p, cmdFeature+3)
	time.AfterFunc(3*time.Second, cancel)
	tr.wait()
	if len(said) != 1 || said[0] != "Net Fusion is on" || <-f.ran != "Net Fusion" {
		t.Errorf("said %q", said)
	}
}

func TestPageAt(t *testing.T) {
	for _, page := range []string{"http://127.0.0.1:8080", "http://127.0.0.1:8080/admin"} {
		if got := pageAt(page, "/admin/dns"); got != "http://127.0.0.1:8080/admin/dns" {
			t.Errorf("%s: %s", page, got)
		}
	}
}
