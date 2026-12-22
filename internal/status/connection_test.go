package status

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

type fakeConnection struct {
	status connection.Status
	err    error
	addErr []error  // What Add says, one after the other.
	done   []string // What was asked of it.
}

func (f *fakeConnection) Add(id string) error {
	f.done = append(f.done, "add "+id)
	if len(f.addErr) == 0 {
		return nil
	}
	err := f.addErr[0]
	f.addErr = f.addErr[1:]
	return err
}

func (f *fakeConnection) Remove(id string) error { f.done = append(f.done, "remove "+id); return f.err }
func (f *fakeConnection) Pick(id string) error   { f.done = append(f.done, "pick "+id); return f.err }

func (f *fakeConnection) Once(context.Context, []servers.Server) (map[string]time.Duration, error) {
	return map[string]time.Duration{"cs2-mumbai": 40600 * time.Microsecond}, f.err
}

type fakeServers struct{ refreshed int }

func (f *fakeServers) Refresh(context.Context) error { f.refreshed++; return nil }

func (f *fakeServers) List() []servers.Server {
	return []servers.Server{{ID: "cs2-mumbai", Game: "CS2", City: "Mumbai"}, {ID: "cs2-tokyo", Game: "CS2", City: "Tokyo"},
		{ID: "valorant-mumbai", Game: "Valorant", City: "Mumbai area", StandIn: true}}
}

func (f *fakeConnection) Status() connection.Status { return f.status }

func (f *fakeConnection) SetOn(on bool) error {
	if f.err == nil {
		f.status.On = on
	}
	return f.err
}

func box(state connection.State, ms float64, lost int) connection.Box {
	return connection.Box{Server: servers.Server{ID: "cs2-mumbai", Game: "CS2", City: "<Mumbai>"}, Address: netip.MustParseAddr("203.0.113.7"), State: state,
		Numbers: connection.Numbers{Measured: 30, Lost: lost, Average: time.Duration(ms * float64(time.Millisecond)), Jitter: time.Millisecond}}
}

func TestConnectionPage(t *testing.T) {
	const good, bad, none = connection.Good, connection.Bad, connection.None
	verdict := func(c connection.Cause, s connection.State) connection.Verdict {
		return connection.Verdict{Cause: c, State: s}
	}
	tests := []struct {
		name   string
		status connection.Status
		want   []string
		not    []string
	}{
		{"off", connection.Status{}, []string{"What Start does", `name="on" value="1"`}, []string{`id="live"`, "Your router"}},
		{"can't ping", connection.Status{On: true, Err: errors.ErrUnsupported}, []string{"measure on this computer", `value="0"`}, []string{"unsupported operation"}},
		{"good", connection.Status{On: true, Link: ping.WiFi, Verdict: verdict(connection.Fine, good), Router: box(good, 1.13, 0), Internet: box(good, 24.4, 1), Game: box(good, 44, 0)},
			[]string{`<span class="kw-up">good</span>`, "Router, internet and CS2 &lt;Mumbai&gt; answer", `1.1<span class="unit"> ms`, `24<span class="unit"> ms`, `3<span class="unit">%`, "WiFi</span>"},
			[]string{"<Mumbai>", "Ethernet"}},
		{"provider", connection.Status{On: true, Link: ping.Cable, Verdict: verdict(connection.Provider, bad), Router: box(good, 1, 0), Internet: box(bad, 0, 30)},
			[]string{`<span class="kw-down">your provider</span>`, "Ethernet cable", "h-down h-broken", `100<span class="unit">%`}, []string{`id="game"`, "CS2"}},
		{"no router", connection.Status{On: true, Verdict: verdict(connection.Fine, good), Router: connection.Box{State: none}, Internet: box(good, 24, 0)},
			[]string{"None on this network", "The internet answers in time."}, nil},
		{"only the internet host is slow", connection.Status{On: true, Verdict: verdict(connection.Fine, good), Router: box(good, 1, 0), Internet: box(bad, 80, 6), Game: box(good, 44, 0)},
			[]string{"Router and CS2 &lt;Mumbai&gt; answer in time."}, []string{"internet and"}},
		{"a mistake of ours", connection.Status{On: true, Verdict: verdict(connection.Unsure, connection.Measuring), Internet: connection.Box{State: connection.Measuring, Err: errors.New("wrong argument")}},
			[]string{"Can&#39;t measure right now", "Can&#39;t ping"}, []string{"a few seconds", "wrong argument"}},
		{"silent game server", connection.Status{On: true, Verdict: verdict(connection.Fine, good), Router: box(good, 1, 0), Internet: box(good, 24, 0), Game: box(connection.Silent, 0, 30)},
			[]string{"Ignores pings", "Router and internet answer"}, []string{`100<span class="unit">%`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _, _ := newTestMonitors(t)
			h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: tt.status}})
			rec := do(h, "GET", "/admin/connection", nil)
			body := rec.Body.String()
			if rec.Code != 200 || !strings.Contains(body, "</html>") {
				t.Fatalf("code %d", rec.Code)
			}
			for _, s := range tt.want {
				if !strings.Contains(body, s) {
					t.Errorf("%q is missing", s)
				}
			}
			for _, s := range tt.not {
				if strings.Contains(body, s) {
					t.Errorf("%q shouldn't be there", s)
				}
			}
			if live := do(h, "GET", "/admin/connection/live", nil); live.Code != 200 || strings.Contains(live.Body.String(), "<html") {
				t.Errorf("live part: code %d, or it's a whole page", live.Code)
			}
		})
	}
}

// Every cause needs words of its own, also ones added later.
func TestHeadlines(t *testing.T) {
	seen := map[string]connection.Cause{}
	for c := connection.Unsure; c <= connection.GameServer; c++ {
		lead, word, _, note := verdictText(connection.Status{Verdict: connection.Verdict{Cause: c}, Game: box(connection.Good, 40, 0)})
		if other, ok := seen[lead+word]; ok || note == "" {
			t.Errorf("%v reads like %v, or has no note", c, other)
		}
		seen[lead+word] = c
	}
}

func TestConnectionSwitch(t *testing.T) {
	m, _, _ := newTestMonitors(t, scheduler.Monitor{Name: "blog", Target: "https://blog.example", Interval: time.Minute})
	c := &fakeConnection{}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c})
	for _, on := range []string{"1", "0"} {
		rec := do(h, "POST", "/admin/connection", url.Values{"on": {on}})
		if rec.Code != 303 || c.status.On != (on == "1") {
			t.Errorf("on=%s: code %d, on is %v", on, rec.Code, c.status.On)
		}
	}
	c.err = errors.New("disk full")
	if rec := do(h, "POST", "/admin/connection", url.Values{"on": {"1"}}); rec.Code != 500 {
		t.Errorf("save failed: code %d", rec.Code)
	}
}

// The page shows someone's home network.
func TestConnectionNotForStrangers(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{}})
	for _, path := range []string{"/admin/connection", "/admin/connection/live"} {
		if code := strangerGets(h, path); code != 403 {
			t.Errorf("%s: code %d, want 403", path, code)
		}
	}
}

func strangerGets(h http.Handler, path string) int {
	r := httptest.NewRequest("GET", path, nil)
	r.Host, r.RemoteAddr = "192.168.1.5:8080", "192.168.1.9:50000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Code
}

func TestConnectionServers(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	known := &fakeServers{}
	b := box(connection.Unstable, 40, 2)
	b.Picked, b.Minute = true, []connection.Ping{400, 1000, connection.Lost, connection.NotMeasured}
	c := &fakeConnection{status: connection.Status{On: true, Servers: []connection.Box{b}, Game: b}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: known})
	body := do(h, "GET", "/admin/connection", nil).Body.String()
	for _, s := range []string{
		`data-set="cs2-mumbai*"`, "CS2 &lt;Mumbai&gt;",
		`<i style="height:40%"></i><i class="w" style="height:100%"></i><i class="x" style="height:100%"></i><i style="height:0%"></i>`,
		`data-id="cs2-tokyo"`, "<h3>Valorant</h3>", "Cloud server nearby, not the game&#39;s own",
	} {
		if !strings.Contains(body, s) {
			t.Errorf("%q is missing", s)
		}
	}

	post := func(what, id string) *httptest.ResponseRecorder {
		return do(h, "POST", "/admin/connection/servers", url.Values{"do": {what}, "id": {id}})
	}
	for _, what := range []string{"add", "pick", "remove"} {
		if rec := post(what, "cs2-tokyo"); rec.Code != 303 {
			t.Errorf("%s: code %d", what, rec.Code)
		}
	}
	if got := strings.Join(c.done, ", "); got != "add cs2-tokyo, pick cs2-tokyo, remove cs2-tokyo" {
		t.Errorf("did %q", got)
	}
	if rec := post("eat", "cs2-tokyo"); rec.Code != 400 {
		t.Errorf("odd request: code %d", rec.Code)
	}
	// Not looked up yet: look it up and try again.
	c.addErr = []error{connection.ErrNoAddress, nil}
	if rec := post("add", "valorant-mumbai"); rec.Code != 303 || known.refreshed != 1 {
		t.Errorf("no address yet: code %d, refreshed %d times", rec.Code, known.refreshed)
	}
	c.addErr = []error{connection.ErrFull}
	if rec := post("add", "cs2-tokyo"); rec.Code != 409 || strings.TrimSpace(rec.Body.String()) != "Only 8 game servers at a time." {
		t.Errorf("full: code %d, %q", rec.Code, rec.Body.String())
	}

	if got := strings.TrimSpace(do(h, "POST", "/admin/connection/pings", nil).Body.String()); got != `{"cs2-mumbai":41}` {
		t.Errorf("pings = %s", got)
	}
	if code := do(h, "GET", "/admin/connection/pings", nil).Code; code != 405 {
		t.Errorf("a website could start the pings with a GET: code %d", code)
	}
	c.status.On = false
	if code := do(h, "POST", "/admin/connection/pings", nil).Code; code != 404 {
		t.Errorf("pinged before Start: code %d", code)
	}
}
