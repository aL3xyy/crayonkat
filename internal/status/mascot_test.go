package status

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/fusion"
	"github.com/aL3xyy/crayonkat/internal/probe"
)

type fakeFusion struct{}

func (fakeFusion) Status() fusion.Status { return fusion.Status{Supported: true, State: fusion.Off} }
func (fakeFusion) SetOn(bool) error      { return nil }
func (fakeFusion) StartTest() error      { return nil }

func TestMascotSwitch(t *testing.T) {
	ms, _, _ := newTestMonitors(t)
	store := NewStore(monitors("blog"))
	store.Record("blog", probe.Result{Status: probe.StatusUp}, time.Now())
	conn := &fakeConnection{}
	menu := NewMenu("")
	h := Handler(store, Options{Monitors: ms, Alerts: newTestControl(t, ""), Menu: menu, Connection: conn, Servers: &fakeServers{}, Fusion: fakeFusion{}})
	// The Connection page has another cat while it measures.
	cats := func(want bool) {
		t.Helper()
		for _, on := range []bool{false, true} {
			conn.status = connection.Status{On: on}
			for _, page := range []string{"/", "/admin/connection", "/admin/connection/live", "/admin/fusion"} {
				rec := do(h, "GET", page, nil)
				if !on && page == "/admin/connection/live" {
					continue // Nothing live to show.
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("%s = %d", page, rec.Code)
				}
				if got := strings.Contains(rec.Body.String(), `class="cat `); got != want {
					t.Errorf("%s, measuring %v: cat %v, want %v", page, on, got, want)
				}
			}
		}
	}
	cats(true)
	rec := do(h, "POST", "/admin/mascot", url.Values{"on": {"0"}, "back": {"/admin/alerts"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/alerts" {
		t.Fatalf("turned off: %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	cats(false)
	if !strings.Contains(do(h, "GET", "/", nil).Body.String(), `aria-label="Show the cat" name="on" value="1"`) {
		t.Error("no switch to bring it back")
	}
	do(h, "POST", "/admin/mascot", url.Values{"on": {"1"}})
	cats(true)
}

// The dashboard without monitors has a cat of its own.
func TestMascotOnEmptyDashboard(t *testing.T) {
	ms, _, _ := newTestMonitors(t)
	menu := NewMenu("")
	h := Handler(NewStore(nil), Options{Monitors: ms, Alerts: newTestControl(t, ""), Menu: menu})
	for _, on := range []bool{true, false} {
		if err := menu.ShowCat(on); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(do(h, "GET", "/admin", nil).Body.String(), `class="cat `); got != on {
			t.Errorf("switch %v: cat %v", on, got)
		}
	}
}

func TestMascotSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	menu := NewMenu(path)
	if err := menu.ShowCat(false); err != nil {
		t.Fatal(err)
	}
	// Other settings live in the same file and mustn't bring it back.
	if err := menu.Pin("alerts", false); err != nil {
		t.Fatal(err)
	}
	if err := menu.Arrange(nil); err != nil {
		t.Fatal(err)
	}
	again := NewMenu(path)
	if again.HasCat() {
		t.Error("the cat is back after a restart")
	}
	if got := top(again); got != "connection fusion dns status admin" {
		t.Errorf("%q on top", got)
	}
}

// Every cat fades in as one piece, so its layers stay free for their
// own animations.
func TestCatsFadeIn(t *testing.T) {
	for name, svg := range cats {
		s := string(svg)
		if strings.Count(s, `<g class="whole">`) != 1 || !strings.HasSuffix(strings.TrimSpace(s), "</g></svg>") {
			t.Errorf("%s doesn't fade in", name)
		}
		if strings.Index(s, `<g class="whole">`) > strings.Index(s, "<path") {
			t.Errorf("%s: a part of it stays behind", name)
		}
	}
}
