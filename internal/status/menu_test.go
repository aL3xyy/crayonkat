package status

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// top says which pages are pinned, in order.
func top(m *Menu) string {
	var ids []string
	_, tabs := m.pages("")
	for _, p := range tabs {
		if p.Pinned {
			ids = append(ids, p.ID)
		}
	}
	return strings.Join(ids, " ")
}

func TestMenuPins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	m := NewMenu(path)
	if got := top(m); got != "connection fusion dns status admin alerts" {
		t.Errorf("at first: %q on top", got)
	}
	if err := m.Pin("admin", false); err != nil {
		t.Fatal(err)
	}
	if got := top(m); got != "connection fusion dns status alerts" {
		t.Errorf("after taking the dashboard off: %q on top", got)
	}
	// What was taken off is saved too. A page added later is in neither
	// list, so it isn't hidden by a file that never heard of it.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != `{"top":["connection","fusion","dns","status","alerts"],"off":["admin"]}` {
		t.Errorf("saved %s", got)
	}
	m = NewMenu(path) // A restart.
	if got := top(m); got != "connection fusion dns status alerts" {
		t.Errorf("after a restart: %q on top", got)
	}
	if err := m.Pin("admin", true); err != nil {
		t.Fatal(err)
	}
	// The order is the one they were pinned in.
	if got := top(m); got != "connection fusion dns status alerts admin" {
		t.Errorf("pinned again: %q on top", got)
	}
	if err := m.Pin("status", true); err != nil { // Already there: it stays put.
		t.Fatal(err)
	}
	if got := top(NewMenu(path)); got != "connection fusion dns status alerts admin" {
		t.Errorf("after pinning a pinned page and a restart: %q on top", got)
	}
	// The sidebar keeps its own order.
	side, _ := m.pages("")
	if side[4].ID != "admin" || side[5].ID != "alerts" {
		t.Errorf("the sidebar moved: %v", side)
	}
	if err := m.Pin("nope", true); err == nil {
		t.Error("pinned a page that doesn't exist")
	}
}

// A file from another version, or one edited by hand.
func TestMenuOddFile(t *testing.T) {
	tests := []struct{ name, file, want string }{
		{"a page this version doesn't have", `{"top":["alerts","future","status"],"off":["admin"]}`, "alerts status connection fusion dns"},
		{"a page the file doesn't know", `{"top":["alerts"],"off":["admin"]}`, "alerts connection fusion dns status"},
		{"twice", `{"top":["alerts","alerts","status","admin"]}`, "alerts status admin connection fusion dns"},
		{"all off", `{"top":[],"off":["connection","fusion","dns","status","admin","alerts"]}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "menu.json")
			if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := top(NewMenu(path)); got != tt.want {
				t.Errorf("%q on top, want %q", got, tt.want)
			}
		})
	}
}

func TestMenuNotSaved(t *testing.T) {
	m := NewMenu(filepath.Join(t.TempDir(), "missing", "menu.json"))
	if err := m.Pin("alerts", false); err == nil {
		t.Fatal("no error for a folder that isn't there")
	}
	if got := top(m); got != "connection fusion dns status admin alerts" {
		t.Errorf("a change that wasn't saved still shows: %q", got)
	}
}

func TestMenuBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := top(NewMenu(path)); got != "connection fusion dns status admin alerts" {
		t.Errorf("broken file: %q on top", got)
	}
}

func TestMenuRequests(t *testing.T) {
	ms, _, _ := newTestMonitors(t)
	menu := NewMenu("")
	h := Handler(NewStore(nil), Options{Monitors: ms, Alerts: newTestControl(t, ""), Menu: menu})
	rec := do(h, "POST", "/admin/menu", url.Values{"page": {"alerts"}, "on": {"0"}, "back": {"/"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("unpin = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := top(menu); got != "connection fusion dns status admin" {
		t.Errorf("%q on top", got)
	}
	// Off the top, but still there for windows too narrow for the sidebar.
	if body := do(h, "GET", "/", nil).Body.String(); !strings.Contains(body, `class="tab extra" data-page="alerts"`) {
		t.Error("an unpinned page can't be reached in a narrow window")
	}
	if rec := do(h, "POST", "/admin/menu", url.Values{"page": {"nope"}, "on": {"1"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown page = %d, want 400", rec.Code)
	}
}
