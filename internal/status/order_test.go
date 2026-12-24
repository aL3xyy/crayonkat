package status

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const usualOrder = "connection fusion dns status admin alerts"

// sideOrder says which pages the sidebar has, from top to bottom.
func sideOrder(m *Menu) string {
	var ids []string
	for _, p := range m.pages("") {
		ids = append(ids, p.ID)
	}
	return strings.Join(ids, " ")
}

func TestOrderIsCleaned(t *testing.T) {
	tests := []struct{ name, saved, want string }{
		{"nothing saved", "", usualOrder},
		{"own order", "dns connection fusion status admin alerts", "dns connection fusion status admin alerts"},
		{"a page this version doesn't have", "dns future connection fusion status admin alerts", "dns connection fusion status admin alerts"},
		{"a page the file doesn't know", "alerts dns", "alerts dns connection fusion status admin"},
		{"twice", "dns dns connection dns fusion status admin alerts", "dns connection fusion status admin alerts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(cleanOrder(strings.Fields(tt.saved)), " "); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// The order shares a file with the pins, so saving one must keep the other.
func TestOrderIsSaved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "menu.json")
	m := NewMenu(path)
	const own = "dns connection fusion status admin alerts"
	if err := m.Order(strings.Fields(own)); err != nil {
		t.Fatal(err)
	}
	if err := m.Pin("alerts", false); err != nil {
		t.Fatal(err)
	}
	m = NewMenu(path) // A restart.
	if got := sideOrder(m); got != own {
		t.Errorf("after a restart: %s", got)
	}
	// The tabs at the top have the same order, without the unpinned one.
	if got := top(m); got != "dns connection fusion status admin" {
		t.Errorf("the pins changed: %q", got)
	}
	// The usual order isn't saved, so a later version can change it.
	if err := m.Order(strings.Fields(usualOrder)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "side") {
		t.Errorf("the usual order is saved: %s", data)
	}
}

func TestOrderNotSaved(t *testing.T) {
	m := NewMenu(filepath.Join(t.TempDir(), "missing", "menu.json"))
	if err := m.Order([]string{"dns"}); err == nil {
		t.Fatal("no error for a folder that isn't there")
	}
	if got := sideOrder(m); got != usualOrder {
		t.Errorf("an order that wasn't saved still shows: %s", got)
	}
}

func TestOrderRequest(t *testing.T) {
	ms, _, _ := newTestMonitors(t)
	menu := NewMenu("")
	h := Handler(NewStore(nil), Options{Monitors: ms, Alerts: newTestControl(t, ""), Menu: menu})
	if rec := do(h, "POST", "/admin/menu/order", url.Values{"pages": {"dns,connection,fusion,status,admin,alerts"}}); rec.Code != http.StatusNoContent {
		t.Fatalf("save = %d", rec.Code)
	}
	body := do(h, "GET", "/admin", nil).Body.String()
	dns, conn := strings.Index(body, `class="rail-row" data-id="dns"`), strings.Index(body, `class="rail-row" data-id="connection"`)
	if dns < 0 || conn < 0 || dns > conn {
		t.Errorf("DNS isn't above Connection: at %d and %d", dns, conn)
	}
}
