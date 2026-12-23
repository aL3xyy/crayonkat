package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// pages is everything in the sidebar, in order. Pinned ones are also tabs at
// the top until someone takes them off.
var pages = []navPage{
	{ID: "connection", Name: "Connection", Path: "/admin/connection", Pinned: true},
	{ID: "fusion", Name: "Net Fusion", Path: "/admin/fusion", Pinned: true},
	{ID: "dns", Name: "DNS", Path: "/admin/dns", Pinned: true},
	{ID: "status", Name: "Status", Path: "/", Pinned: true},
	{ID: "admin", Name: "Dashboard", Path: "/admin", Pinned: true},
	{ID: "alerts", Name: "Alerts", Path: "/admin/alerts", Pinned: true},
}

// navPage is one page in the menu.
type navPage struct {
	ID, Name, Path string
	Pinned         bool
	Open           bool // the page being shown
}

// Menu remembers which pages are pinned to the top, and where the cards of the
// Connection page are, and if the cat is shown. It's saved here and not in the browser, so the app
// window and a browser show the same.
type Menu struct {
	path string

	mu    sync.Mutex
	saved menuFile
}

// menuFile has the pinned pages in the order they were pinned, and the ones
// taken off. Pages that come with a later version are in neither, so they
// start where their default says.
type menuFile struct {
	Top []string `json:"top"`
	Off []string `json:"off,omitempty"`
	// Layout is the rows of the Connection page, nothing for the usual ones.
	Layout [][]string `json:"layout,omitempty"`
	// NoCat hides the cat on every page.
	NoCat bool `json:"no_cat,omitempty"`
}

// NewMenu reads the pins saved at path. An empty path keeps them in memory
// only. A broken file means the usual tabs, with a warning.
func NewMenu(path string) *Menu {
	m := &Menu{path: path}
	if path == "" {
		return m
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &m.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.saved = menuFile{}
		slog.Warn("menu setting unreadable, using the usual tabs", "file", path, "err", err)
	}
	return m
}

// top is the IDs of the pinned pages, from left to right. Needs m.mu.
func (m *Menu) top() []string {
	var top []string
	for _, id := range m.saved.Top {
		if isPage(id) && !slices.Contains(top, id) {
			top = append(top, id)
		}
	}
	for _, p := range pages {
		if p.Pinned && !slices.Contains(top, p.ID) && !slices.Contains(m.saved.Off, p.ID) {
			top = append(top, p.ID)
		}
	}
	return top
}

func isPage(id string) bool {
	return slices.ContainsFunc(pages, func(p navPage) bool { return p.ID == id })
}

// pages is the menu, with the open page marked. side is for the sidebar,
// always in the same order. tabs is for the top: the pinned ones in the order
// they were pinned, then the rest, which only narrow windows show.
func (m *Menu) pages(open string) (side, tabs []navPage) {
	m.mu.Lock()
	top := m.top()
	m.mu.Unlock()
	var rest []navPage
	tabs = make([]navPage, len(top), len(pages))
	for _, p := range pages {
		at := slices.Index(top, p.ID)
		p.Pinned, p.Open = at >= 0, p.ID == open
		side = append(side, p)
		if p.Pinned {
			tabs[at] = p
		} else {
			rest = append(rest, p)
		}
	}
	return side, append(tabs, rest...)
}

var errNoPage = errors.New("no such page")

// Pin puts a page at the top, after the ones already there, or takes it off,
// and saves that.
func (m *Menu) Pin(id string, on bool) error {
	if !isPage(id) {
		return errNoPage
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	is := func(other string) bool { return other == id }
	// New lists, so a save that fails leaves the old ones.
	next := m.saved
	next.Top, next.Off = m.top(), slices.DeleteFunc(slices.Clone(m.saved.Off), is)
	if !on {
		next.Top = slices.DeleteFunc(next.Top, is)
		next.Off = append(next.Off, id)
	} else if !slices.Contains(next.Top, id) {
		next.Top = append(next.Top, id)
	}
	return m.save(next)
}

// save keeps next, unless it can't be written. Needs m.mu.
func (m *Menu) save(next menuFile) error {
	if m.path != "" {
		data, err := json.Marshal(next)
		if err == nil {
			err = files.Replace(m.path, data)
		}
		if err != nil {
			return fmt.Errorf("save menu setting: %w", err)
		}
	}
	m.saved = next
	return nil
}

// pinPage puts a page at the top of the window or takes it off.
func (a *admin) pinPage(w http.ResponseWriter, r *http.Request) {
	err := a.menu.Pin(r.PostFormValue("page"), r.PostFormValue("on") == "1")
	if errors.Is(err, errNoPage) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		slog.Error("save menu setting", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}
