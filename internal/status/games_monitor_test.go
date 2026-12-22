package status

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestShowOnStatusPage(t *testing.T) {
	m, _, _ := newTestMonitors(t, mon("shop"))
	b := box(connection.Good, 40, 0)
	c := &fakeConnection{status: connection.Status{On: true, Servers: []connection.Box{b}, Game: b}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	post := func(do_, id string) *httptest.ResponseRecorder {
		return do(h, "POST", "/admin/connection/servers", url.Values{"do": {do_}, "id": {id}})
	}
	shown := func() bool {
		return strings.Contains(do(h, "GET", "/admin/connection/live", nil).Body.String(), `role="switch" aria-checked="true"`)
	}
	if shown() {
		t.Fatal("on without anyone asking: the page can be public")
	}
	for range 2 { // Twice, like a double click.
		if rec := post("show", "cs2-mumbai"); rec.Code != 303 {
			t.Fatalf("show: %d %s", rec.Code, rec.Body)
		}
	}
	got, ok := m.Get("CS2 Mumbai")
	if want := (scheduler.Monitor{Name: "CS2 Mumbai", Target: "game://cs2-mumbai", Interval: time.Minute}); !ok || got != want || len(m.List()) != 2 {
		t.Fatalf("monitors = %+v", m.List())
	}
	if !shown() {
		t.Error("the switch stays off")
	}
	// Renamed in the dashboard, it's still the same server.
	got.Name = "über server"
	if err := m.Edit("CS2 Mumbai", got); err != nil {
		t.Fatal(err)
	}
	// With a name of its own it's more than a switch: turned off and on again,
	// the name and the history would be gone.
	if rec := post("hide", "cs2-mumbai"); rec.Code != 409 || !strings.Contains(rec.Body.String(), "Über server was") || len(m.List()) != 2 {
		t.Errorf("hide a changed one: %d %s", rec.Code, rec.Body)
	}
	got.Name = "CS2 Mumbai"
	if err := m.Edit("über server", got); err != nil {
		t.Fatal(err)
	}
	if rec := post("hide", "cs2-mumbai"); rec.Code != 303 || len(m.List()) != 1 || shown() {
		t.Errorf("hide: %d, monitors = %+v", rec.Code, m.List())
	}
	// A name can only be there once.
	if err := m.Add(scheduler.Monitor{Name: "CS2 Mumbai", Target: "https://example.com", Interval: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if rec := post("show", "cs2-mumbai"); rec.Code != 409 || !strings.Contains(rec.Body.String(), "CS2 Mumbai") {
		t.Errorf("name taken: %d %s", rec.Code, rec.Body)
	}
	if rec := post("show", "nope"); rec.Code != 409 || len(m.List()) != 2 {
		t.Errorf("unknown server: %d", rec.Code)
	}
}

func TestGameServerForm(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	if body := do(h, "GET", "/admin/new", nil).Body.String(); !strings.Contains(body, `<option value="game">Game server`) || !strings.Contains(body, `<option value="cs2-tokyo" data-name="CS2 Tokyo">`) {
		t.Error("the form doesn't offer game servers")
	}
	form := url.Values{"name": {"Tokyo"}, "kind": {"game"}, "server": {"cs2-tokyo"}, "interval": {"1m"}, "expect-text": {"left over"}}
	if rec := do(h, "POST", "/admin/monitors", form); rec.Code != 303 {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if got, _ := m.Get("Tokyo"); got.Target != "game://cs2-tokyo" || got.Expect.Text != "" {
		t.Errorf("saved %+v", got)
	}
	if body := do(h, "GET", "/admin/monitors/Tokyo/edit", nil).Body.String(); !strings.Contains(body, `<option value="cs2-tokyo" data-name="CS2 Tokyo" selected>`) || strings.Contains(body, `value="cs2-tokyo" placeholder`) {
		t.Error("the edit form doesn't have the server picked")
	}
	for _, id := range []string{"", "nope"} {
		form.Set("name", "Other")
		form.Set("server", id)
		if rec := do(h, "POST", "/admin/monitors", form); rec.Code != 422 || !strings.Contains(rec.Body.String(), "from the list") {
			t.Errorf("server %q: %d", id, rec.Code)
		}
	}
	c.cantPing = true
	if body := do(h, "GET", "/admin/new", nil).Body.String(); strings.Contains(body, `value="game"`) {
		t.Error("offered where nothing can be pinged")
	}
}

// The dashboard and the pages say which server it is, not game://….
func TestGameServerRows(t *testing.T) {
	list := []scheduler.Monitor{{Name: "Val", Target: "game://valorant-mumbai", Interval: time.Minute}}
	m, _, _ := newTestMonitors(t, list...)
	h := Handler(NewStore(list), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{}, Servers: servers.New("")})
	for _, path := range []string{"/", "/admin", "/m/Val"} {
		body := do(h, "GET", path, nil).Body.String()
		if strings.Contains(body, "game://") || !strings.Contains(body, "Ping to Mumbai") || !strings.Contains(body, string(logo("Valorant"))) {
			t.Errorf("%s: no logo or label, or the raw target", path)
		}
	}
}
