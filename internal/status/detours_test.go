package status

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/routers"
)

func TestPastDetours(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 0, 0, 0, time.Local)
	const ms = time.Millisecond
	way := mapStatus().Way
	list := []connection.Session{
		{Start: now.Add(-time.Hour), End: now, State: connection.Going, Game: "CS2", Server: "cs2-dxb",
			Detour: connection.Detour{Ping: 138 * ms, NearPing: 64 * ms, At: now.Add(-50 * time.Minute), Address: way.Address, NearAddress: way.NearAddress, Routers: way.Routers}},
		{Start: now.Add(-24 * time.Hour), End: now.Add(-23 * time.Hour), State: connection.Over, Game: "CS2", Server: "cs2-dxb", Detour: connection.Detour{Ping: 138 * ms, NearPing: 64 * ms}},
		{Start: now.Add(-25 * time.Hour), End: now.Add(-24 * time.Hour), State: connection.Over, Game: "CS2", Server: "gone", Detour: connection.Detour{Ping: 138 * ms, NearPing: 64 * ms}},
	}
	got := toPastDetours(list, now, true, &colombo, "Colombo", mapBook())
	if len(got) != 2 { // Nobody knows where the server of the last one was.
		t.Fatalf("%d detours: %+v", len(got), got)
	}
	d := got[0]
	if d.Name != "CS2 Dubai" || d.When != "Today, 2:00 PM" || !d.Going || d.Ping != "138 ms" || d.Near != "64 ms" || d.Map.Code != "ae" || !d.Known ||
		d.Map.Note != "Your traffic goes through Singapore first. Another server in Dubai responds 74 ms faster." || !d.Map.Send || !strings.Contains(d.Map.Copy, "Measured Dec 25, 2026, 2:10 PM") {
		t.Errorf("detour: %+v", d)
	}
	if want := []mapStop{{"Singapore", "sg"}}; !slices.Equal(d.Stops, want) {
		t.Errorf("stops: %+v", d.Stops)
	}
	if m := d.Map.Data; m.To != "cs2-dxb" || len(m.Servers) != 1 || len(m.Steps) != 9 || m.Ping != 138 || m.Other != 64 || m.Guess != "Colombo" || !m.Checked {
		t.Errorf("on the map: %+v", m)
	}
	// The page puts the list in again when it knows more, also if no city changed.
	set := func(here places.Spot, change func(*routers.Facts)) string {
		book := mapBook()
		f := book.facts[onRoute(3)]
		change(&f)
		book.facts[onRoute(3)] = f
		return mapCard{Past: toPastDetours(list, now, true, &here, "Colombo", book)}.PastSet()
	}
	same := func(*routers.Facts) {}
	before := set(colombo, same)
	if set(colombo, same) != before {
		t.Error("the list changes by itself")
	}
	if set(places.Spot{Lat: 7, Lon: 80}, same) == before {
		t.Error("a corrected location stays out of the list")
	}
	if set(colombo, func(f *routers.Facts) { f.Checking = true }) == before {
		t.Error("the end of the pings stays out of the list")
	}
	// Saved by a version that didn't remember the route.
	if d := got[1]; d.Known || d.Going || len(d.Stops) != 0 || d.Ping != "138 ms" {
		t.Errorf("an old one: %+v", d)
	}
	if got[0].ID == got[1].ID {
		t.Error("two with the same ID")
	}
}

func TestDetoursOnPage(t *testing.T) {
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := mapStatus()
	start := time.Now().Add(-time.Hour)
	unknown := connection.Router{Address: onRoute(77), Ping: 60 * time.Millisecond}
	w.NetGame(connection.Session{Start: start, End: start.Add(time.Minute), State: connection.Over, Game: "CS2", Server: "cs2-dxb",
		Detour: connection.Detour{Ping: 138 * time.Millisecond, NearPing: 64 * time.Millisecond, At: start, Address: s.Way.Address, Routers: append(slices.Clone(s.Way.Routers), unknown)}})
	if err := w.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	m, _, _ := newTestMonitors(t)
	menu := NewMenu(filepath.Join(t.TempDir(), "menu.json"))
	if err := menu.SetPlace(&colombo); err != nil {
		t.Fatal(err)
	}
	book, c := mapBook(), &fakeConnection{status: s}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Menu: menu, Connection: c, Routers: book, History: db})
	body := do(h, "GET", "/admin/connection/live", nil).Body.String()
	_, past, ok := strings.Cut(body, `id="map-past"`)
	for _, want := range []string{"Recent detours", "CS2 Dubai", `src="/admin/flags/sg.svg"`, `src="/admin/flags/ae.svg"`, "Show on map", `class="lvl High"`} {
		if !ok || !strings.Contains(past, want) {
			t.Errorf("the list of detours is missing %q", want)
		}
	}
	// The game was played with the page closed, so nobody looked up its routers yet.
	if !slices.Contains(book.looked, onRoute(77)) {
		t.Errorf("looked up %v", book.looked)
	}
	_, data, _ := strings.Cut(past, `<script type="application/json">`)
	data, _, _ = strings.Cut(data, "</script>")
	var onMap mapData
	if err := json.Unmarshal([]byte(data), &onMap); err != nil || len(onMap.Steps) != 10 {
		t.Errorf("%d steps for the map, %v", len(onMap.Steps), err)
	}
}

func TestFlags(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, "")})
	rec := do(h, "GET", "/admin/flags/sg.svg", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" || !strings.HasPrefix(rec.Body.String(), "<svg") {
		t.Errorf("flag: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, name := range []string{"zz.svg", "sg", "..%2fflags%2fsg.svg"} {
		if rec := do(h, "GET", "/admin/flags/"+name, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	for code, want := range map[string]string{"SG": "sg", "sg": "sg", "": "", "ZZ": "", "../x": ""} {
		if got := flagOf(code); got != want {
			t.Errorf("flagOf(%q) = %q", code, got)
		}
	}
}

// The page checks a server by itself, smaller than the button does.
func TestCheckWayByItself(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: mapStatus()}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c})
	do(h, "POST", "/admin/connection/way", url.Values{"id": {"cs2-dxb"}})
	do(h, "POST", "/admin/connection/way", url.Values{"id": {"cs2-dxb"}, "auto": {"1"}})
	if want := []string{"way cs2-dxb true", "way cs2-dxb false"}; !slices.Equal(c.done, want) {
		t.Errorf("asked for %q, want %q", c.done, want)
	}
}
