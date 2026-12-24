package status

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

func testWay(ping, near int) connection.Way {
	ms := time.Millisecond
	return connection.Way{
		Server:  servers.Server{ID: "cs2-dxb", Game: "CS2", City: "Dubai"},
		Address: netip.MustParseAddr("203.0.113.1"), Checked: time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC),
		Ping: time.Duration(ping) * ms, NearPing: time.Duration(near) * ms, NearAddress: netip.MustParseAddr("203.0.113.2"),
		Near:    servers.Server{ID: "valorant-dubai", Game: "Valorant", City: "Dubai", Host: "ec2.me-central-1.amazonaws.com"},
		Routers: []connection.Router{{Address: netip.MustParseAddr("192.168.1.1"), Ping: ms}, {}, {}, {Address: netip.MustParseAddr("203.0.113.44"), Ping: 130 * ms}, {}},
		Arrived: ping > 0,
	}
}

func TestWayCard(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.FixedZone("IST", 5*3600+1800))
	tunnel := false
	card := func(w connection.Way) *wayCard {
		s := connection.Status{On: true, Way: w, Tunnel: tunnel}
		s.Game.Server = servers.Server{ID: "cs2-dxb", Game: "CS2", City: "Dubai"}
		return toWayCard(s, now)
	}
	if toWayCard(connection.Status{On: true}, now) != nil {
		t.Error("a card without a server")
	}
	if c := card(connection.Way{}); c.Lead != "Not checked yet" || c.Checked != "" || c.Rows != nil || c.Bars != nil || c.Copy != "" {
		t.Errorf("before: %+v", c)
	}
	for _, tc := range []struct {
		ping, near  int
		lead, state string
		note, help  string
		bars        int
	}{
		{138, 64, "Your route takes a detour", "degraded", "Another server in Dubai responds 74 ms faster", "send them these results", 2},
		{66, 64, "No detour found", "up", "within the normal range", "", 2},
		{30, 90, "No detour found", "up", "responds faster than the other server in Dubai", "", 2},
		{66, 0, "No comparison available", "", "found no other server in Dubai to compare with", "", 0},
		{0, 64, "The server did not respond", "", "try again in a few minutes", "", 0},
	} {
		c := card(testWay(tc.ping, tc.near))
		if c.Lead != tc.lead || c.State != tc.state || !strings.Contains(c.Note, tc.note) || c.Checked != "today, 3:00 PM" || len(c.Bars) != tc.bars {
			t.Errorf("%d and %d: %+v", tc.ping, tc.near, c)
		}
		if !strings.Contains(c.Help, tc.help) || (tc.help == "") != (c.Help == "") || c.Send != (tc.help != "") {
			t.Errorf("%d and %d: help %q, send %v", tc.ping, tc.near, c.Help, c.Send)
		}
	}

	// At midnight, "today" turns into "yesterday" on a page that's still open.
	before := card(testWay(138, 64))
	now = now.Add(12 * time.Hour)
	if after := card(testWay(138, 64)); after.Checked != "yesterday, 3:00 PM" || after.Set == before.Set {
		t.Errorf("the next day: %+v", after)
	}

	c := card(testWay(138, 64))
	bars := []wayBar{{"CS2 Dubai", "Your game server", "138 ms", 100}, {"Another server in Dubai", "Run by Amazon", "64 ms", 46}}
	if !slices.Equal(c.Bars, bars) {
		t.Errorf("bars = %+v", c.Bars)
	}
	want := []wayRow{
		{"1", "Your router", "192.168.1.1", "1.0 ms"},
		{"2 to 3", "", "", ""},
		{"4", "Internet", "203.0.113.44", "130 ms"},
		{"5", "", "", ""},
		{"6", "CS2 Dubai", "203.0.113.1", "138 ms"},
	}
	if !slices.Equal(c.Rows, want) {
		t.Errorf("rows = %+v", c.Rows)
	}
	const text = `My traffic to Dubai appears to take a longer route than necessary.

203.0.113.1: 138 ms (server in Dubai)
203.0.113.2: 64 ms (another server in Dubai)

Two servers in the same city should have a similar ping. Could you please check the routing to 203.0.113.1?

Route to 203.0.113.1:
1  Your router  1.0 ms
2 to 3  No response
4  203.0.113.44  130 ms
5  No response
6  203.0.113.1  138 ms

Measured Dec 22, 2026, 3:00 PM (UTC+05:30) with CrayonKat`
	if c.Copy != text {
		t.Errorf("text:\n%s", c.Copy)
	}

	// Through a VPN, the provider can't do anything about the route.
	tunnel = true
	if c := card(testWay(138, 64)); c.Send || !strings.Contains(c.Help, "VPN") || c.Rows[0].Where != "VPN" || strings.Contains(c.Copy, "router") || strings.Contains(c.Copy, "Could you") || !strings.Contains(c.Copy, "through a VPN") {
		t.Errorf("with a VPN: %+v", c)
	}
}

// Nothing answered at all, so there's no route to point to.
func TestWaySilent(t *testing.T) {
	w := testWay(0, 0)
	s := connection.Status{On: true, Way: w}
	s.Game.Server = w.Server
	if c := toWayCard(s, time.Now()); !strings.Contains(c.Note, "The full route below") {
		t.Errorf("with a route: %q", c.Note)
	}
	s.Way.Routers = nil
	if c := toWayCard(s, time.Now()); strings.Contains(c.Note, "below") || c.Rows != nil {
		t.Errorf("without one: %q", c.Note)
	}
}

// Many games' own servers can't be pinged. The card must not claim it did.
func TestWayStandIn(t *testing.T) {
	w := testWay(138, 64)
	w.Server = servers.Server{ID: "apex-dubai", Game: "Apex Legends", City: "Dubai", StandIn: true, Host: "dynamodb.me-central-1.amazonaws.com"}
	s := connection.Status{On: true, Way: w}
	s.Game.Server = w.Server
	if c := toWayCard(s, time.Now()); c.Bars[0].About != "Stands in for the game server" {
		t.Errorf("about = %q", c.Bars[0].About)
	}
}

func TestWayWhere(t *testing.T) {
	for _, tc := range []struct {
		step         int
		addr         string
		tunnel       bool
		where, shown string
	}{
		{0, "192.168.1.1", false, "Your router", "Your router"},
		{1, "192.168.0.1", false, "Local network", "Local network"},
		{3, "192.168.50.1", false, "Your provider", "192.168.50.1"}, // Some providers use these too.
		{1, "10.20.0.1", false, "Your provider", "10.20.0.1"},
		{2, "100.64.0.1", false, "Your provider", "100.64.0.1"},
		{3, "203.0.113.9", false, "Internet", "203.0.113.9"},
		{0, "10.2.0.1", true, "VPN", "VPN"},
		{1, "10.3.0.1", true, "VPN", "VPN"},
		{1, "203.0.113.9", true, "Internet", "203.0.113.9"},
	} {
		addr := netip.MustParseAddr(tc.addr)
		where := wayWhere(tc.step, addr, tc.tunnel)
		if where != tc.where {
			t.Errorf("step %d, %s, tunnel %v: %q, want %q", tc.step, tc.addr, tc.tunnel, where, tc.where)
		}
		// What only exists at home stays out of the text for the provider.
		if got := (wayRow{Where: where, Address: tc.addr}).sent(); got != tc.shown {
			t.Errorf("%s in the text: %q, want %q", tc.addr, got, tc.shown)
		}
	}
}

func TestWayOnPage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true, Way: testWay(138, 64)}}
	c.status.Game.Server = c.status.Way.Server
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	body := do(h, "GET", "/admin/connection/live", nil).Body.String()
	for _, want := range []string{"Your route takes a detour", "Another server in Dubai", "No response", `<th scope="col">IP address</th>`, `data-copy="My traffic to Dubai`, "Copy results for your provider", "Check again"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the page", want)
		}
	}
	check := func() int {
		return do(h, "POST", "/admin/connection/way", url.Values{"id": {"cs2-dxb"}}).Code
	}
	if code := check(); code != 303 || c.done[len(c.done)-1] != "way cs2-dxb" {
		t.Errorf("code %d, asked for %v", code, c.done)
	}
	for err, want := range map[error]int{connection.ErrBusy: 409, connection.ErrNotWatched: 409, connection.ErrUnknown: 500} {
		c.err = err
		if code := check(); code != want {
			t.Errorf("%v: code %d", err, code)
		}
	}
}
