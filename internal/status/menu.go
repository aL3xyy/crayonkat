package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/places"
)

// pages is everything in the sidebar, in the usual order. Pinned ones are also
// tabs at the top until someone takes them off.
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

// menuFile has the pinned pages and the ones taken off, in no special order. Pages that come with a later version are in neither, so they
// start where their default says.
type menuFile struct {
	Top []string `json:"top"`
	Off []string `json:"off,omitempty"`
	// Side is the order of the sidebar, nothing for the usual one.
	Side []string `json:"side,omitempty"`
	// Layout is the rows of the Connection page, nothing for the usual ones.
	Layout [][]string `json:"layout,omitempty"`
	// Wide is its rows in the wide layout, nothing if they follow Layout.
	Wide [][]string `json:"layout_wide,omitempty"`
	// NoCat hides the cat on every page.
	NoCat bool `json:"no_cat,omitempty"`
	// Place is where the player is on the map, nothing if they didn't say.
	Place *places.Spot `json:"place,omitempty"`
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

// top is the IDs of the pinned pages. Needs m.mu.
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

// pages is the menu, in the order someone dragged the sidebar to, with the open
// page marked. The tabs at the top are the same list, and only narrow windows
// show the ones that aren't pinned.
func (m *Menu) pages(open string) []navPage {
	m.mu.Lock()
	top, order := m.top(), cleanOrder(m.saved.Side)
	m.mu.Unlock()
	var list []navPage
	for _, id := range order {
		p := pages[slices.IndexFunc(pages, func(p navPage) bool { return p.ID == id })]
		p.Pinned, p.Open = slices.Contains(top, id), id == open
		list = append(list, p)
	}
	return list
}

var errNoPage = errors.New("no such page")

// Pin puts a page at the top or takes it off, and saves that.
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

// cleanOrder makes an order for the sidebar from whatever was saved. Every page
// is in the result once, so a file from another version can't hide one.
func cleanOrder(saved []string) []string {
	var order []string
	for _, id := range saved {
		if isPage(id) && !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	for _, p := range pages {
		if !slices.Contains(order, p.ID) {
			order = append(order, p.ID)
		}
	}
	return order
}

// Order saves the order of the sidebar. The usual one is saved as nothing, so
// it can still change in a later version.
func (m *Menu) Order(ids []string) error {
	ids = cleanOrder(ids)
	if slices.Equal(ids, cleanOrder(nil)) {
		ids = nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.saved
	next.Side = ids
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

// Place is where the player is, nil if they didn't say.
func (m *Menu) Place() *places.Spot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saved.Place == nil || !m.saved.Place.Valid() { // Someone changed the file.
		return nil
	}
	at := *m.saved.Place
	return &at
}

// SetPlace saves it, to about a kilometer. Nil removes it.
func (m *Menu) SetPlace(at *places.Spot) error {
	if at != nil {
		at = &places.Spot{Lat: math.Round(at.Lat*100) / 100, Lon: math.Round(at.Lon*100) / 100}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.saved
	next.Place = at
	return m.save(next)
}

// orderPages saves the order of the sidebar.
func (a *admin) orderPages(w http.ResponseWriter, r *http.Request) {
	if err := a.menu.Order(strings.Split(r.PostFormValue("pages"), ",")); err != nil {
		slog.Error("save sidebar order", "err", err)
		http.Error(w, "The order couldn't be saved.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
