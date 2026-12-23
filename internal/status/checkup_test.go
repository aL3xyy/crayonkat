package status

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

func goodCheckup() connection.Checkup {
	const ms = time.Millisecond
	return connection.Checkup{Link: ping.Cable, Speed: 1e9, Router: box(connection.Good, 1, 0), Internet: box(connection.Good, 22, 0), DNS: 12 * ms, OtherDNS: 25 * ms,
		Busy: connection.Busy{Idle: 22 * ms, Down: connection.Loaded{Ping: 40 * ms, Speed: 187.4e6}, Up: connection.Loaded{Ping: 45 * ms, Speed: 2.5e9}}}
}

func TestCheckupView(t *testing.T) {
	tests := []struct {
		name  string
		spoil func(c *connection.Checkup)
		lead  string
		first string // ID, word and state of the first row.
		tip   string // Part of its tip.
	}{
		{"all good", func(*connection.Checkup) {}, "Everything looks good", "link Good up", ""},
		{"slow cable", func(c *connection.Checkup) { c.Speed = 100e6 }, "One thing to look at", "link Slow degraded", "another one"},
		{"weak WiFi", func(c *connection.Checkup) { c.Link, c.Speed = ping.WiFi, 24e6 }, "One thing to look at", "link Weak degraded", "closer"},
		{"100 Mbps is fine for WiFi", func(c *connection.Checkup) { c.Link, c.Speed = ping.WiFi, 100e6 }, "Everything looks good", "link Good up", ""},
		{"unknown link", func(c *connection.Checkup) { c.Link, c.Speed = "", 0 }, "Everything looks good", "router Good up", ""},
		{"no router", func(c *connection.Checkup) { c.Speed, c.Router = 0, connection.Box{} }, "Everything looks good", "internet Good up", ""},
		{"provider", func(c *connection.Checkup) { c.Internet = box(connection.Bad, 80, 6) }, "One thing to look at", "internet Bad down", "provider"},
		{"home", func(c *connection.Checkup) {
			c.Router, c.Internet = box(connection.Unstable, 9, 2), box(connection.Bad, 80, 6)
		}, "2 things to look at", "internet Bad down", "router first"},
		{"silent router", func(c *connection.Checkup) {
			c.Router, c.Internet = box(connection.Silent, 0, 5), box(connection.Bad, 80, 6)
		}, "One thing to look at", "internet Bad down", "can't be measured"},
		{"too fast", func(c *connection.Checkup) { c.BusyErr = connection.ErrTooFast }, "Everything looks good", "busy Not tested waiting", "so fast"},
		{"shaky line", func(c *connection.Checkup) {
			c.Internet, c.BusyErr = box(connection.Bad, 30, 12), connection.ErrShaky
		}, "One thing to look at", "internet Bad down", "provider"},
		{"slow DNS", func(c *connection.Checkup) { c.DNS = 180 * time.Millisecond }, "One thing to look at", "dns Slow degraded", "ping in games stays the same"},
		{"both slow", func(c *connection.Checkup) { c.DNS, c.OtherDNS = 180*time.Millisecond, 170*time.Millisecond }, "Everything looks good", "link Good up", ""},
		{"DNS down", func(c *connection.Checkup) { c.DNS = 0 }, "One thing to look at", "dns No answer down", "Restart"},
		{"grade D", func(c *connection.Checkup) { c.Busy.Up.Ping = 300 * time.Millisecond }, "One thing to look at", "busy Grade D down", "SQM"},
		{"couldn't fill it", func(c *connection.Checkup) { c.BusyErr = connection.ErrNoLoad }, "Everything looks good", "busy Not tested waiting", "later"},
		{"no internet", func(c *connection.Checkup) {
			c.Internet, c.DNS, c.OtherDNS, c.BusyErr = box(connection.Silent, 0, 5), 0, 0, connection.ErrNoneAnswered
		}, "The internet didn't answer", "internet Ignores pings waiting", ""},
	}
	for _, tt := range tests {
		c := goodCheckup()
		tt.spoil(&c)
		res := checkupView(c)
		r := res.Rows[0]
		if got := r.ID + " " + r.Word + " " + r.State; res.Lead != tt.lead || got != tt.first {
			t.Errorf("%s: %q, first %q", tt.name, res.Lead, got)
		}
		if !strings.Contains(r.Tip, tt.tip) || (tt.tip == "") != (r.Tip == "") {
			t.Errorf("%s: tip %q", tt.name, r.Tip)
		}
	}
}

func TestCheckupAnswer(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{checkup: goodCheckup()}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c})
	run := func(busy string) (int, string) {
		rec := do(h, "POST", "/admin/connection/checkup", url.Values{"busy": {busy}})
		return rec.Code, rec.Body.String()
	}
	if code, _ := run("1"); code != 404 {
		t.Errorf("stopped: code %d", code)
	}
	c.status.On = true
	_, body := run("1")
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) != 2 || lines[0] != `{"step":"ping"}` || !strings.Contains(lines[1], "Grade A") || !strings.Contains(lines[1], "2.5 Gbps") || strings.Contains(lines[1], "Last time") {
		t.Errorf("got %s", body)
	}
	// After a change people want to see if it helped.
	c.checkup.Internet = box(connection.Good, 30, 0)
	if _, body = run("0"); strings.Count(body, "Last time") != 1 || !strings.Contains(body, `Last time: \u003cspan class=\"ms-up\"\u003e22 ms`) || strings.Contains(body, "Grade") {
		t.Errorf("second: %s", body)
	}
	c.err = connection.ErrBusy
	if code, _ := run("0"); code != 409 {
		t.Errorf("busy: code %d", code)
	}
	c.err = errors.New("secret reason")
	if _, body = run("0"); !strings.Contains(body, `"error"`) || strings.Contains(body, "secret") {
		t.Errorf("failed: %s", body)
	}
}

// It's in the settings, so on every page, and not on the Connection page itself.
func TestCheckupInSettings(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c})
	page := func(path string) string { return do(h, "GET", path, nil).Body.String() }
	for _, path := range []string{"/", "/admin", "/admin/connection"} {
		if body := page(path); strings.Count(body, `data-pane="checkup"`) != 1 || strings.Count(body, `id="check-run"`) != 1 {
			t.Errorf("%s: no checkup in the settings", path)
		}
	}
	if strings.Contains(page("/admin/connection/live"), "Checkup") {
		t.Error("still on the Connection page")
	}
	// The same while it's stopped: a page that's open can't know, so Start
	// asks and says what to do.
	c.status.On = false
	if !strings.Contains(page("/admin"), `id="check-run"`) {
		t.Error("gone while it's stopped")
	}
	c.cantPing = true
	if strings.Contains(page("/admin"), `data-pane="checkup"`) {
		t.Error("offered where it can't work")
	}
}

type fakeProvider struct {
	name string
	on   bool
}

func (f *fakeProvider) Name(string) (string, bool) { return f.name, f.on }
func (f *fakeProvider) SetOn(on bool) error        { f.on = on; return nil }

func TestProviderName(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	p := &fakeProvider{}
	c := &fakeConnection{status: connection.Status{On: true, Internet: box(connection.Good, 22, 0)}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Provider: p})
	page := func() string { return do(h, "GET", "/admin/connection", nil).Body.String() }
	if body := page(); !strings.Contains(body, "Show your provider") {
		t.Error("it starts off, with a button")
	}
	if rec := do(h, "POST", "/admin/connection/provider", url.Values{"on": {"1"}}); rec.Code != 303 || !p.on {
		t.Errorf("code %d, on %v", rec.Code, p.on)
	}
	p.name = "Tom & Co"
	if body := page(); !strings.Contains(body, ">Hide</button>") || !strings.Contains(body, "Tom &amp; Co") || strings.Contains(body, "Show your provider") {
		t.Error("the name is missing")
	}
}
