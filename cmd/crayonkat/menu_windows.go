package main

import (
	"context"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/aL3xyy/crayonkat/internal/status"
)

// features are the switches in the menu of the icon, from status.Quick.
type features interface {
	Menu() []status.QuickItem
	Run(context.Context, status.QuickItem) status.Said
}

// The commands of the menu. The features come after them, in order.
const (
	cmdOpen uintptr = 1 + iota
	cmdQuit
	cmdFeature
)

// For AppendMenuW, from winuser.h.
const (
	menuGray    = 0x0001
	menuChecked = 0x0008
	menuPopup   = 0x0010
	menuLine    = 0x0800
)

// popup is a menu that's being filled.
type popup struct {
	handle uintptr
	items  []status.QuickItem // What can be clicked. The first one is cmdFeature.
}

func newMenu() uintptr {
	h, _, _ := user32.NewProc("CreatePopupMenu").Call()
	return h
}

func appendMenu(menu, flags, id uintptr, label string) {
	label = strings.ReplaceAll(label, "&", "&&") // One alone underlines the next letter.
	text, err := windows.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	_, _, _ = user32.NewProc("AppendMenuW").Call(menu, flags, id, uintptr(unsafe.Pointer(text)))
}

// add puts items into menu, which is p's own one or one inside of it. Windows
// frees those together with it.
func (p *popup) add(menu uintptr, items []status.QuickItem) {
	for _, it := range items {
		var flags uintptr
		if it.Gray {
			flags |= menuGray
		}
		if it.On {
			flags |= menuChecked
		}
		switch {
		case it.Line:
			appendMenu(menu, menuLine, 0, "")
		case len(it.Items) > 0:
			if in := newMenu(); in != 0 {
				p.add(in, it.Items)
				appendMenu(menu, flags|menuPopup, in, it.Label)
			}
		default:
			id := cmdFeature + uintptr(len(p.items))
			p.items = append(p.items, it)
			appendMenu(menu, flags, id, it.Label)
			if it.On && it.Choice {
				_, _, _ = user32.NewProc("CheckMenuRadioItem").Call(menu, id, id, id, 0) // A dot.
			}
		}
	}
}

// menu is what a right-click on the icon opens.
func (t *tray) menu() {
	const (
		rightAlign, bottomAlign   = 0x0008, 0x0020
		returnChoice, rightButton = 0x0100, 0x0002
	)
	p := t.fillMenu()
	if p.handle == 0 {
		return
	}
	defer func() { _, _, _ = user32.NewProc("DestroyMenu").Call(p.handle) }()

	var at struct{ x, y int32 }
	_, _, _ = user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&at)))
	// Without these two calls the menu stays open when people click elsewhere.
	// Microsoft's page for TrackPopupMenu says to do it like this.
	_, _, _ = user32.NewProc("SetForegroundWindow").Call(t.hwnd)
	choice, _, _ := user32.NewProc("TrackPopupMenu").Call(p.handle, rightAlign|bottomAlign|returnChoice|rightButton,
		uintptr(at.x), uintptr(at.y), 0, t.hwnd, 0)
	_, _, _ = user32.NewProc("PostMessageW").Call(t.hwnd, 0, 0, 0)
	t.choose(p, choice)
}

func (t *tray) fillMenu() popup {
	p := popup{handle: newMenu()}
	if p.handle == 0 {
		return p
	}
	if t.features != nil {
		if items := t.features.Menu(); len(items) > 0 {
			p.add(p.handle, append(items, status.QuickItem{Line: true}))
		}
	}
	appendMenu(p.handle, 0, cmdOpen, "Open CrayonKat")
	appendMenu(p.handle, 0, cmdQuit, "Quit")
	return p
}

// choose does what was clicked. 0 is a click next to the menu.
func (t *tray) choose(p popup, choice uintptr) {
	switch {
	case choice == cmdOpen:
		t.openPage()
	case choice == cmdQuit:
		// Saving the history can take some seconds. Gone at once feels right.
		if t.page != nil {
			_, _, _ = user32.NewProc("ShowWindow").Call(t.page.hwnd, showHide)
		}
		t.removeIcon()
		t.quit()
	case choice >= cmdFeature && choice-cmdFeature < uintptr(len(p.items)):
		it := p.items[choice-cmdFeature]
		if it.Page != "" {
			t.openAt(it.Page)
			return
		}
		// Not on this thread: the window would hang while Windows asks for
		// permission.
		go func() {
			said := t.features.Run(t.ctx, it)
			select {
			case t.news <- news{said, it.Shown}:
				post(t.hwnd, msgNews, 0, 0)
			case <-t.ctx.Done():
			}
		}()
	}
}

// openAt opens the window on one of the pages. One that still starts can't be
// told yet, so it asks startAt later.
func (t *tray) openAt(path string) {
	if t.page != nil && t.page.eval != nil {
		t.page.eval(fmt.Sprintf("location.href=%q", path))
	} else {
		t.goTo = path
	}
	t.openPage()
}

// startAt is where a new window starts: on the page someone asked for, or last.
func (t *tray) startAt(last string) string {
	if t.goTo != "" {
		last, t.goTo = pageAt(last, t.goTo), ""
	}
	return last
}

// news is how a click in the menu went.
type news struct {
	said  status.Said
	shown string // The page that shows it.
}

// hearNews tells how the clicks in the menu went.
func (t *tray) hearNews() {
	for {
		select {
		case n := <-t.news:
			if n.said.Title != "" && t.icon {
				t.balloon(n.said.Title, n.said.Text)
			}
			if n.shown != "" && t.page != nil && t.page.eval != nil {
				t.page.eval(fmt.Sprintf(reloadScript, n.shown))
			}
		default:
			return
		}
	}
}

// reloadScript loads the page again if it's the one that shows the change. With a
// window open in it, like a running test, something typed in or a page of the
// sidebar being dragged, it waits. The Alerts page takes the event and only
// renews its status.
const reloadScript = `(function wait(){
  if(location.pathname!==%q||!document.dispatchEvent(new Event("ck-switched",{cancelable:true})))return;
  var typed=[].some.call(document.querySelectorAll("input:not([type=hidden],[type=color]),textarea"),function(i){return i.checkVisibility()&&i.value!==i.defaultValue});
  if(typed||document.querySelector("dialog[open],:popover-open,.sorting"))setTimeout(wait,1000);else location.reload();
})()`
