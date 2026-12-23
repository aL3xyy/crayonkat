package status

import (
	"net/netip"
	"net/url"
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
		Near:    servers.Server{ID: "valorant-dubai", Game: "Valorant", City: "Dubai"},
		Routers: []connection.Router{{Address: netip.MustParseAddr("192.168.1.1"), Ping: ms}, {}, {}, {Address: netip.MustParseAddr("203.0.113.44"), Ping: 130 * ms}, {}},
		Arrived: ping > 0,
	}
}

func TestWayCard(t *testing.T) {
	now := time.Date(2026, 12, 22, 20, 0, 0, 0, time.FixedZone("IST", 5*3600+1800))
	card := func(w connection.Way) *wayCard {
		s := connection.Status{On: true, Way: w}
		s.Game.Server = servers.Server{ID: "cs2-dxb", Game: "CS2", City: "Dubai"}
		return toWayCard(s, now)
	}
	if toWayCard(connection.Status{On: true}, now) != nil {
		t.Error("a card without a server")
	}
	if c := card(connection.Way{}); c.Lead != "Not checked yet" || c.Checked != "" || c.Rows != nil {
		t.Errorf("before: %+v", c)
	}
	for _, tc := range []struct {
		ping, near  int
		lead, state string
		note        string
	}{
		{138, 64, "Your traffic takes a detour", "degraded", "138 ms, but only 64 ms to another server in Dubai"},
		{66, 64, "No detour", "up", "66 ms, and 64 ms to"},
		{66, 0, "Nothing to compare with", "", "No other server in Dubai"},
		{0, 64, "No answer", "", "CS2 Dubai didn't answer"},
	} {
		if c := card(testWay(tc.ping, tc.near)); c.Lead != tc.lead || c.State != tc.state || !strings.Contains(c.Note, tc.note) || c.Checked != "today, 3:00 PM" {
			t.Errorf("%d and %d: %+v", tc.ping, tc.near, c)
		}
	}

	// At midnight, "today" turns into "yesterday" on a page that's still open.
	before := card(testWay(138, 64))
	now = now.Add(12 * time.Hour)
	if after := card(testWay(138, 64)); after.Checked != "yesterday, 3:00 PM" || after.Set == before.Set {
		t.Errorf("the next day: %+v", after)
	}

	c := card(testWay(138, 64))
	want := []wayRow{{"1", "Your router", "1.0 ms"}, {"2 to 3", "", ""}, {"4", "203.0.113.44", "130 ms"}, {"5", "", ""}, {"6", "CS2 Dubai", "138 ms"}}
	if len(c.Rows) != len(want) {
		t.Fatalf("rows = %+v", c.Rows)
	}
	for i := range want {
		if c.Rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, c.Rows[i], want[i])
		}
	}
	const text = `My traffic to Dubai takes a detour.

203.0.113.1: 138 ms (server in Dubai)
203.0.113.2: 64 ms (another server in Dubai)

Route to 203.0.113.1:
1  Your router  1.0 ms
2 to 3  no answer
4  203.0.113.44  130 ms
5  no answer
6  CS2 Dubai  138 ms

Measured Dec 22, 2026, 3:00 PM (UTC+05:30) with CrayonKat`
	if c.Copy != text {
		t.Errorf("text:\n%s", c.Copy)
	}
}

func TestWayOnPage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true, Way: testWay(138, 64)}}
	c.status.Game.Server = c.status.Way.Server
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	body := do(h, "GET", "/admin/connection/live", nil).Body.String()
	for _, want := range []string{"Your traffic takes a detour", `<span class="ms-down">138 ms</span>, but only <span class="ms-up">64 ms</span>`, "No answer", `data-copy="My traffic to Dubai`, "Check again"} {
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
