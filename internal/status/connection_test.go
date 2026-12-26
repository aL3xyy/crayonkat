package status

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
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
	addErr []error       // What Add says, one after the other.
	done   []string      // What was asked of it.
	slow   time.Duration // How long the tests take.

	cantPing bool
	pinged   []servers.Server // What Once was asked for.
	recent   map[string][]connection.Ping
	checkup  connection.Checkup
}

func (f *fakeConnection) Recent(id string) ([]connection.Ping, int64) {
	return f.recent[id], time.Now().Unix()
}

func (f *fakeConnection) CanPing() bool { return !f.cantPing }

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

func (f *fakeConnection) SetFollow(on bool) error {
	f.done = append(f.done, fmt.Sprint("follow ", on))
	return f.err
}

func (f *fakeConnection) SetOnRoute(on bool) error {
	f.done = append(f.done, fmt.Sprint("route ", on))
	return f.err
}

func (f *fakeConnection) SetGoogle(on bool) error {
	f.done = append(f.done, fmt.Sprint("google ", on))
	return f.err
}

// wait takes as long as a real test, or until nobody waits for the answer.
func (f *fakeConnection) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(f.slow):
		return nil
	}
}

func (f *fakeConnection) CheckWay(ctx context.Context, id string, full bool) error {
	if err := f.wait(ctx); err != nil {
		return err
	}
	f.done = append(f.done, fmt.Sprint("way ", id, " ", full))
	return f.err
}

func (f *fakeConnection) Once(_ context.Context, list []servers.Server) (map[string]time.Duration, error) {
	f.pinged = list
	return map[string]time.Duration{"cs2-mumbai": 40600 * time.Microsecond}, f.err
}

func (f *fakeConnection) Try(ctx context.Context, list []servers.Server) ([]connection.Trial, error) {
	if err := f.wait(ctx); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	var trials []connection.Trial
	for i, s := range list {
		trials = append(trials, connection.Trial{Server: s, Play: connection.Play(i), Numbers: connection.Numbers{Measured: 20, Lost: i, Average: 40 * time.Millisecond}})
	}
	return trials, nil
}

func (f *fakeConnection) Checkup(ctx context.Context, busy bool, step func(connection.Step)) (connection.Checkup, error) {
	if err := f.wait(ctx); err != nil {
		return connection.Checkup{}, err
	}
	if errors.Is(f.err, connection.ErrBusy) {
		return connection.Checkup{}, f.err
	}
	step(connection.StepPing)
	if !busy {
		f.checkup.BusyErr = connection.ErrNotAsked
	}
	return f.checkup, f.err
}

type fakeServers struct{ refreshed int }

func (f *fakeServers) Refresh(context.Context) error { f.refreshed++; return nil }

func (f *fakeServers) List() []servers.Server {
	return []servers.Server{{ID: "cs2-mumbai", Game: "CS2", City: "Mumbai"}, {ID: "cs2-tokyo", Game: "CS2", City: "Tokyo"},
		{ID: "valorant-mumbai", Game: "Valorant", City: "Mumbai area", StandIn: true, Host: "cloud.example"}}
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
		{"off", connection.Status{}, []string{"What Start does", "RIPE NCC", "Globalping", "Team Cymru", `name="on" value="1"`}, []string{`id="live"`, "Your router"}},
		{"can't ping", connection.Status{On: true, Err: errors.ErrUnsupported}, []string{"t be measured here", `value="0"`}, []string{"unsupported operation"}},
		{"good", connection.Status{On: true, Link: ping.WiFi, Verdict: verdict(connection.Fine, good), Router: box(good, 1.13, 0), Internet: box(good, 24.4, 1), Game: box(good, 44, 0)},
			[]string{`<span class="kw-up">good</span>`, "Router, internet and CS2 &lt;Mumbai&gt; are responding normally", `1.1<span class="unit"> ms`, `24<span class="unit"> ms`, `3<span class="unit">%`, "WiFi</span>"},
			[]string{"<Mumbai>", "Ethernet"}},
		{"provider", connection.Status{On: true, Link: ping.Cable, Verdict: verdict(connection.Provider, bad), Router: box(good, 1, 0), Internet: box(bad, 0, 30)},
			[]string{`<span class="kw-down">your provider</span>`, "Ethernet cable", "h-down h-broken", `100<span class="unit">%`}, []string{`id="game"`, "CS2"}},
		{"no router", connection.Status{On: true, Verdict: verdict(connection.Fine, good), Router: connection.Box{State: none}, Internet: box(good, 24, 0)},
			[]string{"None on this network", "The internet is responding normally."}, nil},
		{"only the internet host is slow", connection.Status{On: true, Verdict: verdict(connection.Fine, good), Router: box(good, 1, 0), Internet: box(bad, 80, 6), Game: box(good, 44, 0)},
			[]string{"Router and CS2 &lt;Mumbai&gt; are responding normally."}, []string{"internet and"}},
		{"a mistake of ours", connection.Status{On: true, Verdict: verdict(connection.Unsure, connection.Measuring), Internet: connection.Box{State: connection.Measuring, Err: errors.New("wrong argument")}},
			[]string{"t be measured right now", "Can&#39;t ping"}, []string{"a few seconds", "wrong argument"}},
		{"silent game server", connection.Status{On: true, Verdict: verdict(connection.Fine, good), Router: box(good, 1, 0), Internet: box(good, 24, 0), Game: box(connection.Silent, 0, 30)},
			[]string{"Ignores pings", "Router and internet are responding normally"}, []string{`100<span class="unit">%`}},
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
	for c := connection.Unsure; c <= connection.LineBusy; c++ {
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

// A big download isn't a problem with the connection, so it isn't yellow.
func TestLineBusyBox(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	for _, tt := range []struct {
		internet connection.State
		busy     bool
		want     string
	}{
		{connection.Unstable, false, "h-degraded"},
		{connection.Unstable, true, "h-busy"},
		{connection.Bad, true, "h-busy"},
		{connection.Good, true, "h-up"},
	} {
		c := &fakeConnection{status: connection.Status{On: true, Busy: tt.busy, Router: box(connection.Good, 1, 0), Internet: box(tt.internet, 90, 0)}}
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c})
		body := do(h, "GET", "/admin/connection", nil).Body.String()
		if strings.Contains(body, "</i>Under load") != (tt.want == "h-busy") {
			t.Errorf("%v, busy %v: wrong label", tt.internet, tt.busy)
		}
		if want := `class="hop ` + tt.want + ` has-by" id="internet"`; !strings.Contains(body, want) {
			t.Errorf("%v, busy %v: no %s", tt.internet, tt.busy, want)
		}
	}
}

func TestGameOffTheRoute(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	b := box(connection.Good, 40, 0)
	b.Picked = true
	c := &fakeConnection{status: connection.Status{On: true, Verdict: connection.Verdict{Cause: connection.Fine}, Router: box(connection.Good, 1, 0), Internet: box(connection.Good, 20, 0), Servers: []connection.Box{b}, Game: b}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c})
	const hide, show = `aria-label="Hide CS2 &lt;Mumbai&gt;"`, `id="vacant"`
	for _, tt := range []struct {
		name            string
		off             bool
		playing         string
		box, hide, show bool
	}{
		{"on the route", false, "", true, true, false},
		{"off the route", true, "", false, false, true},
		{"while playing it", false, b.Server.Game, true, false, false}, // It would come right back.
		{"while playing another game", false, "TF2", true, true, false},
	} {
		c.status.OffRoute, c.status.Playing = tt.off, tt.playing
		body := do(h, "GET", "/admin/connection", nil).Body.String()
		for want, has := range map[string]bool{`id="game-ping"`: tt.box, hide: tt.hide, show: tt.show, `<div class="srv on" data-picked>`: tt.box, `<div class="srv" data-picked>`: !tt.box, "Mumbai&gt; are responding normally": tt.box} {
			if strings.Contains(body, want) != has {
				t.Errorf("%s: %s there: %v", tt.name, want, !has)
			}
		}
	}
	for value, want := range map[string]string{"1": "route true", "0": "route false"} {
		c.done = nil
		if r := do(h, "POST", "/admin/connection/route", url.Values{"on": {value}}); r.Code != 303 || strings.Join(c.done, ", ") != want {
			t.Errorf("on=%s: code %d, did %q", value, r.Code, c.done)
		}
	}
	c.done = nil
	if r := do(h, "POST", "/admin/connection/route", url.Values{"on": {"maybe"}}); r.Code != 400 || c.done != nil {
		t.Errorf("odd request: code %d, did %q", r.Code, c.done)
	}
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
		`data-set="cs2-mumbai*"`, `class="hop-n ms-up" id="game-ping"`, "CS2 &lt;Mumbai&gt;",
		`<i style="height:40%"></i><i class="w" style="height:100%"></i><i class="x" style="height:100%"></i><i style="height:0%"></i>`,
		`data-id="cs2-tokyo"`, "Valorant</h3>", `data-smooth="70" data-playable="120"`,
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
	if len(c.pinged) != 3 {
		t.Errorf("pinged %v, want all", c.pinged)
	}
	// The form wants one game.
	do(h, "POST", "/admin/connection/pings", url.Values{"game": {"Valorant"}})
	if len(c.pinged) != 1 || c.pinged[0].ID != "valorant-mumbai" {
		t.Errorf("pinged %v for Valorant", c.pinged)
	}
	if code := do(h, "POST", "/admin/connection/pings", url.Values{"game": {"Chess"}}).Code; code != 404 {
		t.Errorf("a game nobody has: code %d", code)
	}
	if code := do(h, "GET", "/admin/connection/pings", nil).Code; code != 405 {
		t.Errorf("a website could start the pings with a GET: code %d", code)
	}
	// Not a 200, or the page would keep its dashes for a minute.
	c.err = context.DeadlineExceeded
	if code := do(h, "POST", "/admin/connection/pings", nil).Code; code != 503 {
		t.Errorf("no time for the pings: code %d", code)
	}
	c.status.On = false
	if code := do(h, "POST", "/admin/connection/pings", nil).Code; code != 404 {
		t.Errorf("pinged before Start: code %d", code)
	}
}

func TestGameTest(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	try := func(game string) (int, string) {
		rec := do(h, "POST", "/admin/connection/test", url.Values{"game": {game}})
		return rec.Code, rec.Body.String()
	}
	tests := []struct {
		name, game string
		cause      connection.Cause
		err        error
		code       int
		want       []string
		not        string
	}{
		{"fine", "CS2", connection.Fine, nil, 200, []string{"Smooth on Mumbai", "your best server", "Tokyo", "packet loss 5%", "st-degraded"}, "Valorant"},
		{"stand-in", "Valorant", connection.Fine, nil, 200, []string{"Smooth on Mumbai area", "your best server"}, "earby"},
		{"trouble at home", "CS2", connection.Home, nil, 200, []string{"Your own connection has problems"}, "your best server"},
		{"network gone", "CS2", connection.NoConnection, nil, 200, []string{"has no network"}, "your best server"},
		{"network gone, stand-in", "Valorant", connection.NoConnection, nil, 200, []string{"has no network"}, "your best server"},
		{"two at once", "CS2", connection.Fine, connection.ErrBusy, 409, []string{"Another test is running"}, "log"},
		{"no such game", "<b>", connection.Fine, nil, 400, []string{"no servers"}, "<b>"},
		{"nobody answers", "CS2", connection.Fine, connection.ErrNoneAnswered, 502, []string{"None of the CS2 servers"}, "log"},
		{"our mistake", "CS2", connection.Fine, errors.New("wrong argument"), 500, []string{"CrayonKat's log"}, "wrong argument"},
	}
	for _, tt := range tests {
		c.status.Verdict.Cause, c.err = tt.cause, tt.err
		code, body := try(tt.game)
		if code != tt.code || strings.Contains(body, tt.not) {
			t.Errorf("%s: code %d, or %q is in there: %s", tt.name, code, tt.not, body)
		}
		for _, s := range tt.want {
			if !strings.Contains(body, s) {
				t.Errorf("%s: %q is missing in %s", tt.name, s, body)
			}
		}
	}
	if code := do(h, "GET", "/admin/connection/test", nil).Code; code != 405 {
		t.Errorf("a website could start a test with a GET: code %d", code)
	}
	c.status.On = false
	if code, _ := try("CS2"); code != 404 {
		t.Errorf("tested before Start: code %d", code)
	}
}

// The web server gives a request only a while, to arrive and to be answered.
// These take longer than that.
func TestSlowTestsGetMoreTime(t *testing.T) {
	const limit = 200 * time.Millisecond
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true}, checkup: goodCheckup(), slow: 3 * limit}
	srv := httptest.NewUnstartedServer(Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}}))
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = limit, limit
	// Without it, the read limit counts for idle connections too, and one could
	// be closed just when the next test uses it.
	srv.Config.IdleTimeout = time.Minute
	srv.Start()
	defer srv.Close()
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, tt := range []struct {
		path string
		form url.Values
		code int
		want string
	}{
		{"test", url.Values{"game": {"CS2"}}, 200, "Smooth on Mumbai"},
		{"checkup", url.Values{"busy": {"1"}}, 200, "Grade A"},
		{"way", url.Values{"id": {"cs2-mumbai"}}, 303, ""},
	} {
		t.Run(tt.path, func(t *testing.T) {
			resp, err := client.PostForm(srv.URL+"/admin/connection/"+tt.path, tt.form)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if body, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != tt.code || !strings.Contains(string(body), tt.want) {
				t.Errorf("code %d, err %v, body %q", resp.StatusCode, err, body)
			}
		})
		t.Run(tt.path+" without its form", func(t *testing.T) {
			conn, err := net.Dial("tcp", srv.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err := fmt.Fprintf(conn, "POST /admin/connection/%s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: 1000\r\n\r\n", tt.path, srv.Listener.Addr()); err != nil {
				t.Fatal(err)
			}
			if err := conn.SetReadDeadline(time.Now().Add(10 * limit)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, conn); errors.Is(err, os.ErrDeadlineExceeded) {
				t.Error("the connection is still open")
			}
		})
	}
}

// Green, yellow and red in the list, with the limits of the test window.
func TestPingColors(t *testing.T) {
	for _, tc := range []struct {
		ping time.Duration
		want string
	}{
		{0, ""}, {9 * time.Millisecond, "ms-up"}, {69 * time.Millisecond, "ms-up"}, {70 * time.Millisecond, "ms-degraded"},
		// It says 70 ms, so it gets the color of 70.
		{69600 * time.Microsecond, "ms-degraded"}, {69400 * time.Microsecond, "ms-up"},
		{119 * time.Millisecond, "ms-degraded"}, {120 * time.Millisecond, "ms-down"}, {400 * time.Millisecond, "ms-down"},
	} {
		b := connection.Box{State: connection.Good, Numbers: connection.Numbers{Measured: 30, Average: tc.ping}}
		if got := pingColor(toHop("x", "X", b).Ping); got != tc.want {
			t.Errorf("%v is %q, want %q", tc.ping, got, tc.want)
		}
	}
}

func TestColoredTexts(t *testing.T) {
	for in, want := range map[string]string{
		"Usually 47 ms, trouble on 4 of 29 days.":             `Usually <span class="ms-up">47 ms</span>, trouble on 4 of 29 days.`,
		"70 ms normally, 130 ms while downloading (187 Mbps)": `<span class="ms-degraded">70 ms</span> normally, <span class="ms-down">130 ms</span> while downloading (187 Mbps)`,
		// A jitter of 20 is not good, a ping of 20 is.
		"20 ms, jitter 20 ms, packet loss 0%": `<span class="ms-up">20 ms</span>, jitter <span class="ms-degraded">20 ms</span>, packet loss 0%`,
		"Jitter 0.4 ms":                       `Jitter <span class="ms-up">0.4 ms</span>`,
		"jitter 60 ms":                        `jitter <span class="ms-down">60 ms</span>`,
		"jitter –, <b>":                       "jitter –, &lt;b&gt;",
	} {
		if got := string(colored(in)); got != want {
			t.Errorf("%q is %s, want %s", in, got, want)
		}
	}
	if got := jitterColor("–"); got != "" {
		t.Errorf("no jitter is %q", got)
	}
}

func TestNetwork(t *testing.T) {
	home := connection.Status{Router: connection.Box{Address: netip.MustParseAddr("192.168.1.1")}}
	tunnel := home
	tunnel.Tunnel = true
	if network(home) == network(tunnel) {
		t.Errorf("a tunnel is the same network: %q", network(home))
	}
}

func TestAboutTheServers(t *testing.T) {
	for _, tt := range []struct {
		server servers.Server
		addr   string
		want   []string
		not    string
	}{
		{servers.Server{ID: "pubg-mumbai", Game: "PUBG", City: "Mumbai", StandIn: true, Host: "dynamodb.ap-south-1.amazonaws.com"}, "203.0.113.7",
			[]string{"<span>Run by</span><b>Amazon</b><span>IP address</span><b>203.0.113.7</b>", `aria-label="About PUBG Mumbai"`, "<dt>Address</dt><dd>dynamodb.ap-south-1.amazonaws.com</dd>", "<dt>IP address</dt><dd>203.0.113.7</dd>", "PUBG's own servers don't answer pings"}, "runs both"},
		{servers.Server{ID: "cs2-tokyo", Game: "CS2", City: "Tokyo"}, "203.0.113.9",
			[]string{"<b>Valve</b>", "<b>203.0.113.9</b>", "Valve runs both this server and CS2"}, "<dt>Address</dt>"},
		{servers.Server{ID: "fortnite-eu", Game: "Fortnite", City: "Europe", Host: "ping-eu.ds.on.epicgames.com"}, "",
			[]string{"<b>Epic</b>", "Epic runs both this server and Fortnite"}, "IP address</dt>"},
	} {
		b := connection.Box{Server: tt.server, State: connection.Good}
		if tt.addr != "" {
			b.Address = netip.MustParseAddr(tt.addr)
		}
		m, _, _ := newTestMonitors(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: connection.Status{On: true, Game: b, Servers: []connection.Box{b}}}})
		boxes, list, _ := strings.Cut(do(h, "GET", "/admin/connection/live", nil).Body.String(), `id="servers"`)
		for _, want := range tt.want {
			if !strings.Contains(boxes, want) {
				t.Errorf("%s: no %q", tt.server.ID, want)
			}
		}
		if strings.Contains(boxes, tt.not) {
			t.Errorf("%s: %q shouldn't be there", tt.server.ID, tt.not)
		}
		// The list below only has numbers.
		if strings.Contains(list, "About "+tt.server.Name()) || tt.addr != "" && strings.Contains(list, tt.addr) {
			t.Errorf("%s: the details are in the list too", tt.server.ID)
		}
	}
}
