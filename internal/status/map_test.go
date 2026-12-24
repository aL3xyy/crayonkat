package status

import (
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/provider"
	"github.com/aL3xyy/crayonkat/internal/routers"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

const (
	inSingapore = "1234.sgw.equinix.com"
	inFrankfurt = "ffm-bb2-link.ip.twelve99.net"
)

// fakeBook knows some routers.
type fakeBook struct {
	facts  map[netip.Addr]routers.Facts
	looked []netip.Addr
	way    []netip.Addr // The last one.
}

func (f *fakeBook) Look(list, way []netip.Addr, _ string) {
	f.looked, f.way = append(f.looked, list...), way
}

func (f *fakeBook) Get(a netip.Addr) (routers.Facts, bool) {
	facts, ok := f.facts[a]
	return facts, ok
}

func onRoute(last byte) netip.Addr { return netip.AddrFrom4([4]byte{203, 0, 113, last}) }

// mapBook has the routers of mapStatus. Two sources agree about the second one.
func mapBook() *fakeBook {
	return &fakeBook{facts: map[netip.Addr]routers.Facts{
		onRoute(1): {Name: inSingapore},
		onRoute(2): {Name: inSingapore, Located: routers.Located{City: "Singapore", Country: "Singapore", Spot: places.Spot{Lat: 1.29, Lon: 103.86}, Measured: true}},
		onRoute(3): {Name: "core7.example.com.om.", Owner: provider.Owner{Name: "Example Net", ASN: "64500"}},
	}}
}

// mapStatus is someone in Colombo with a detour to Dubai, over Singapore.
func mapStatus(routers ...connection.Router) connection.Status {
	const ms = time.Millisecond
	if routers == nil {
		routers = []connection.Router{
			{Address: netip.MustParseAddr("192.168.1.1"), Ping: ms}, {}, {Address: netip.MustParseAddr("10.0.0.1"), Ping: 9 * ms},
			{Address: netip.MustParseAddr("10.0.0.2"), Ping: 8 * ms}, {Address: onRoute(1), Ping: 50 * ms}, {Address: onRoute(2), Ping: 52 * ms}, {}, {},
			{Address: onRoute(3), Ping: 128 * ms},
		}
	}
	dubai := servers.Server{ID: "cs2-dxb", Game: "CS2", City: "Dubai"}
	w := testWay(138, 64)
	w.Routers = routers
	return connection.Status{On: true, Way: w, Game: connection.Box{Server: dubai, State: connection.Good, Numbers: connection.Numbers{Measured: 30, Average: 139 * ms}},
		Servers: []connection.Box{{Server: dubai, Picked: true, State: connection.Good, Numbers: connection.Numbers{Measured: 30, Average: 139 * ms}},
			{Server: servers.Server{ID: "valorant-mumbai", Game: "Valorant", City: "Mumbai", StandIn: true}}},
		Long: connection.Numbers{Measured: 600, Lost: 3}}
}

var colombo = places.Spot{Lat: 6.93, Lon: 79.85}

func TestMapCard(t *testing.T) {
	card := func(s connection.Status, here *places.Spot) *mapCard {
		return toMapCard(s, toWayCard(s, time.Now()), here, mapBook())
	}
	if card(connection.Status{On: true}, &colombo) != nil {
		t.Error("a map without a server")
	}

	c := card(mapStatus(), &colombo)
	if c.City != "Dubai" || c.Ping != "139 ms" || c.CheckedPing != "138 ms" || c.Loss != "0.5%" || c.State != "degraded" || c.Lead != "Your route takes a detour" ||
		c.Note != "Your traffic goes through Singapore first. Another server in Dubai responds 74 ms faster." {
		t.Errorf("card: %+v", c)
	}
	want := []mapRow{
		{Step: "1", From: 0, To: 0, Where: "Your router", Place: "Your router", Ping: "1.0 ms"},
		{Step: "2", From: 1, To: 1},
		{Step: "3 to 4", From: 2, To: 3, Where: "Your provider", Place: "Your provider", Ping: "8.0 ms"}, // Together, nothing tells them apart.
		{Step: "5", From: 4, To: 4, Where: "Internet", Place: "Singapore", Code: "sg", Level: routers.Medium, Network: "equinix.com", Ping: "50 ms"},
		{Step: "6", From: 5, To: 5, Where: "Internet", Place: "Singapore", Code: "sg", Level: routers.High, Network: "equinix.com", Ping: "52 ms"},
		{Step: "7 to 8", From: 6, To: 7},
		{Step: "9", From: 8, To: 8, Where: "Internet", Place: "Location unknown", Network: "Example Net", Ping: "128 ms"},
	}
	if !slices.Equal(c.Rows, want) {
		t.Errorf("rows:\n%+v\nwant\n%+v", c.Rows, want)
	}
	stages := []mapStage{{0, "Your network", "1.0 ms"}, {1, "Your provider", "8.0 ms"}, {2, "Internet", "128 ms"}}
	if !slices.Equal(c.Stages, stages) {
		t.Errorf("stages: %+v", c.Stages)
	}
	d := c.Data
	if d.To != "cs2-dxb" || d.Name != "CS2 server" || d.Ping != 139 || d.Other != 64 || !d.Checked || *d.Here != colombo || len(d.Servers) != 2 || d.Servers[1].City != "Mumbai" {
		t.Errorf("data: %+v", d)
	}
	if i := d.Steps[8].Info; i.Title != "Location unknown" || i.Network != "Example Net (AS64500)" || i.Name != "core7.example.com.om" || i.Address != "203.0.113.3" || i.Ping != "128 ms" || len(i.Why) == 0 {
		t.Errorf("about step 9: %+v", i)
	}
	if i := d.Steps[1].Info; i.Title != "No response" || i.Address != "" || i.Ping != "" || len(i.Why) == 0 {
		t.Errorf("about a silent step: %+v", i)
	}
	// The better source of the two counts for the stop, and both networks are on its label.
	if d.Steps[4].Level != routers.High || d.Steps[4].Nets != "equinix.com" || d.Steps[5].Same != "stop" {
		t.Errorf("in Singapore: %+v, %+v", d.Steps[4], d.Steps[5])
	}
	// The second router in Singapore belongs to the same stop.
	var stops, silent []int
	for i, s := range d.Steps {
		if s.Spot != nil {
			stops = append(stops, i)
		}
		if s.Silent {
			silent = append(silent, i)
		}
	}
	if !slices.Equal(stops, []int{4}) || !slices.Equal(silent, []int{1, 6, 7}) || d.Steps[7].Stage != 2 {
		t.Errorf("stops %v, silent %v in %+v", stops, silent, d.Steps)
	}
}

// Only a good source puts a router on the map, and only once per city.
func TestMapPlaces(t *testing.T) {
	card := func(ping int, name string, here *places.Spot) *mapCard {
		s := mapStatus(connection.Router{Address: netip.MustParseAddr("192.168.1.1"), Ping: time.Millisecond}, connection.Router{Address: onRoute(9), Ping: time.Duration(ping) * time.Millisecond})
		return toMapCard(s, toWayCard(s, time.Now()), here, &fakeBook{facts: map[netip.Addr]routers.Facts{onRoute(9): {Name: name}}})
	}
	near := places.Spot{Lat: 1.3, Lon: 103.8}
	for _, tc := range []struct {
		name  string
		ping  int
		host  string
		here  *places.Spot
		place string
		same  string
		onMap bool
	}{
		{"it fits", 50, inSingapore, &colombo, "Singapore", "", true},
		{"too fast to be there", 5, inFrankfurt, &colombo, "Location unknown", "", false},
		{"no name", 50, "", &colombo, "Location unknown", "", false},
		{"nobody can check it without a place", 50, inSingapore, nil, "Location unknown", "", false},
		{"in the player's own city", 5, inSingapore, &near, "Singapore", "you", false},
		{"in the city of the server", 130, "ae1.cr1-dxb1.ip4.gtt.net", &colombo, "Dubai", "goal", false},
		{"only next to the server", 138, "", &colombo, "Probably near Dubai", "goal", false},
	} {
		c := card(tc.ping, tc.host, tc.here)
		if s := c.Data.Steps[1]; c.Rows[1].Place != tc.place || s.Same != tc.same || s.Spot != nil != tc.onMap {
			t.Errorf("%s: %q, %+v", tc.name, c.Rows[1].Place, s)
		}
	}
}

// A router that was measured from too far away is on the map too, but the text above it only
// names cities with a better source.
func TestMapRough(t *testing.T) {
	s, book := mapStatus(), mapBook()
	f := book.facts[onRoute(3)]
	f.Located = routers.Located{City: "Muscat", Spot: places.Spot{Lat: 23.58, Lon: 58.41}, Measured: true, Nearest: 8}
	book.facts[onRoute(3)] = f
	c := toMapCard(s, toWayCard(s, time.Now()), &colombo, book)
	if at := c.Data.Steps[8]; at.Spot == nil || at.City != "Muscat" || at.Level != routers.Low || at.Nets != "Example Net" || c.Rows[6].Place != "Probably Muscat" || strings.Contains(c.Note, "Muscat") {
		t.Errorf("%+v, %q, %q", at, c.Rows[6].Place, c.Note)
	}
}

// The box shows from where a router was pinged, the closest first.
func TestMapPings(t *testing.T) {
	s, book := mapStatus(), mapBook()
	f := book.facts[onRoute(2)]
	f.Check = routers.Check{Done: true, Replies: []routers.Reply{{City: "Singapore", Spot: f.Located.Spot, MS: 1.52}, {City: "Delhi", Spot: places.Spot{Lat: 28.6, Lon: 77.2}, MS: 76.7}, {City: "Chennai", Spot: places.Spot{Lat: 13, Lon: 80}}}}
	book.facts[onRoute(2)] = f
	book.facts[onRoute(3)] = routers.Facts{Checking: true}
	c := toMapCard(s, toWayCard(s, time.Now()), &colombo, book)
	if want := []mapPing{{"Singapore", "1.5 ms", 2}, {"Delhi", "77 ms", 100}, {"Chennai", "No response", 0}}; !slices.Equal(c.Data.Steps[5].Info.Pings, want) {
		t.Errorf("%+v", c.Data.Steps[5].Info.Pings)
	}
	if !c.Data.Steps[8].Info.Checking || c.Data.Steps[5].Info.Checking {
		t.Error("doesn't say that it's being pinged")
	}
}

func TestMapNotes(t *testing.T) {
	card := func(change func(*connection.Status)) *mapCard {
		s := mapStatus()
		change(&s)
		return toMapCard(s, toWayCard(s, time.Now()), &colombo, mapBook())
	}
	for _, tc := range []struct {
		name, note string
		other      float64
		change     func(*connection.Status)
	}{
		{"not checked", "checks the path of your traffic automatically", 0, func(s *connection.Status) { s.Way = connection.Way{} }},
		{"a detour nobody can place", "does not reveal where the detour leads", 64, func(s *connection.Status) { s.Way.Routers = nil }},
		{"no detour", "Your traffic goes through Singapore.", 0, func(s *connection.Status) { s.Way.NearPing = s.Way.Ping }},
		{"no detour, no places", "most likely takes a normal route", 0, func(s *connection.Status) { s.Way.NearPing, s.Way.Routers = s.Way.Ping, nil }},
		{"nothing to compare with", "no other server in Dubai", 0, func(s *connection.Status) { s.Way.NearPing = 0 }},
		{"no answer", "try again", 0, func(s *connection.Status) { s.Way.Ping = 0 }},
	} {
		if c := card(tc.change); !strings.Contains(c.Note, tc.note) || c.Data.Other != tc.other {
			t.Errorf("%s: %q, other %v", tc.name, c.Note, c.Data.Other)
		}
	}
	c := card(func(s *connection.Status) { s.Tunnel = true })
	if c.Stages[0].Name != "VPN" || strings.Contains(c.Note, "provider") || !strings.Contains(c.Note, "Your VPN or traffic mode chooses the route") || c.Send {
		t.Errorf("with a VPN: %+v", c)
	}
	// Many games' own servers can't be pinged. The map must not claim it did.
	if c := card(func(s *connection.Status) { s.Game.Server.StandIn = true }); c.Data.Name != "Stands in for CS2" {
		t.Errorf("with a stand-in: %q", c.Data.Name)
	}
	// Seconds after the start there's no loss to speak of yet.
	if c := card(func(s *connection.Status) { s.Long = connection.Numbers{Measured: 5, Lost: 1} }); c.Loss != "" {
		t.Errorf("loss after 5 pings: %s", c.Loss)
	}
	if c := card(func(s *connection.Status) { s.Playing = "CS2" }); !c.Playing || c.Chips[0].Note != "Playing now" || c.Chips[1].Note != "Valorant" {
		t.Errorf("while playing: %+v", c.Chips)
	}
}

type fakeHome struct {
	at      *places.Spot
	city    string
	looking bool
	asked   int
}

func (f *fakeHome) Where(string) (*places.Spot, string, bool) {
	f.asked++
	return f.at, f.city, f.looking
}

// Nobody should have to say where they are, but what they say counts more.
func TestMapFindsHome(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	s := mapStatus()
	s.Router.Address = netip.MustParseAddr("192.168.1.1")
	c, home, menu := &fakeConnection{status: s}, &fakeHome{looking: true}, NewMenu("")
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Menu: menu, Connection: c, Home: home, Routers: mapBook()})
	has := func(when, want string) {
		t.Helper()
		if body := do(h, "GET", "/admin/connection/live", nil).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s: %s is missing", when, want)
		}
	}
	has("at first", `"here":null,"guess":"","looking":true`)
	*home = fakeHome{at: &colombo, city: "Colombo"}
	has("found", `"here":{"lat":6.93,"lon":79.85},"guess":"Colombo","looking":false`)
	has("found", "goes through Singapore first")
	*home = fakeHome{}
	has("not found", `"here":null,"guess":"","looking":false`)

	*home = fakeHome{at: &colombo, city: "Colombo"}
	c.status.Tunnel = true // The VPN's city isn't where the player is.
	has("with a VPN", `"here":null`)
	c.status.Tunnel = false
	if err := menu.SetPlace(&places.Spot{Lat: 1, Lon: 2}); err != nil {
		t.Fatal(err)
	}
	has("clicked", `"here":{"lat":1,"lon":2},"guess":""`)
	if home.asked != 0 {
		t.Error("asked though it wasn't needed")
	}
}

func TestMapOnThePage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	path := filepath.Join(t.TempDir(), "menu.json")
	s := mapStatus()
	book := mapBook()
	book.facts[onRoute(3)] = routers.Facts{Name: "<b>x.example.com", Owner: provider.Owner{Name: "<b>x."}}
	c := &fakeConnection{status: s}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Menu: NewMenu(path), Connection: c, Routers: book})
	page := func() string { return do(h, "GET", "/admin/connection/live", nil).Body.String() }
	if body := page(); !strings.Contains(body, `id="map-data"`) || !strings.Contains(body, `"here":null`) || strings.Contains(body, "<b>x.") {
		t.Error("the map before a place is set is wrong")
	}
	for _, tc := range []struct {
		lat, lon string
		code     int
	}{
		{"6.93123", "79.85456", http.StatusNoContent},
		{"", "79", http.StatusBadRequest}, {"91", "0", http.StatusBadRequest}, {"0", "181", http.StatusBadRequest},
		{"NaN", "0", http.StatusBadRequest}, {"x", "y", http.StatusBadRequest},
	} {
		if rec := do(h, "POST", "/admin/connection/place", url.Values{"lat": {tc.lat}, "lon": {tc.lon}}); rec.Code != tc.code {
			t.Errorf("%s, %s: code %d, want %d", tc.lat, tc.lon, rec.Code, tc.code)
		}
	}
	if body := page(); !strings.Contains(body, `"here":{"lat":6.93,"lon":79.85}`) || !strings.Contains(body, "goes through Singapore first") {
		t.Error("the place isn't on the map")
	}
	if at := NewMenu(path).Place(); at == nil || *at != colombo { // A restart.
		t.Errorf("saved: %v", at)
	}
	if rec := do(h, "POST", "/admin/connection/place", url.Values{"lat": {""}, "lon": {""}}); rec.Code != http.StatusNoContent || NewMenu(path).Place() != nil {
		t.Errorf("removing it: code %d", rec.Code)
	}
	if err := os.WriteFile(path, []byte(`{"top":[],"place":{"lat":500,"lon":0}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if at := NewMenu(path).Place(); at != nil {
		t.Errorf("a place that doesn't exist: %v", at)
	}

	// The page looks up public routers nobody asked about yet, also after a check
	// that started by itself. The button asks again about all of them.
	if len(book.looked) != 0 {
		t.Errorf("looked up %v again", book.looked)
	}
	delete(book.facts, onRoute(2))
	page()
	if want := []netip.Addr{onRoute(2)}; !slices.Equal(book.looked, want) {
		t.Errorf("the page looked up %v, want %v", book.looked, want)
	}
	if want := []netip.Addr{onRoute(1), onRoute(2), onRoute(3)}; !slices.Equal(book.way, want) {
		t.Errorf("the page says %v is the way, want %v", book.way, want) // The others say where it can be.
	}
	book.facts[onRoute(2)], book.looked = routers.Facts{}, nil
	do(h, "POST", "/admin/connection/way", url.Values{"id": {"cs2-dxb"}})
	if want := []netip.Addr{onRoute(1), onRoute(2), onRoute(3)}; !slices.Equal(book.looked, want) {
		t.Errorf("the button looked up %v, want %v", book.looked, want)
	}

	// The script goes through both lists, so they may be empty but not null.
	c.status.Way = connection.Way{}
	if body := page(); !strings.Contains(body, `"checked":false`) || strings.Contains(body, `"steps":null`) || strings.Contains(body, `"servers":null`) {
		t.Error("before the first check the script gets no list")
	}

	c.status = connection.Status{On: true}
	if body := page(); !strings.Contains(body, `<div id="map" data-set=""></div>`) {
		t.Error("the map shows without a game server")
	}
	if rec := do(h, "GET", "/admin/connection/land", nil); rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "M") || rec.Header().Get("Cache-Control") == "" {
		t.Errorf("land: code %d", rec.Code)
	}
}
