package status

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/servers"
)

func TestEveryGameHasALogo(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range servers.New(filepath.Join(t.TempDir(), "servers.json")).List() {
		seen[s.Game] = true
		if logo(s.Game) == "" {
			t.Errorf("%s has none", s.Game)
		}
	}
	if len(seen) != len(logos) {
		t.Errorf("%d games, %d logos", len(seen), len(logos))
	}
	// It goes into the page as it is, more than once.
	for game, svg := range logos {
		for _, bad := range []string{"<script", "http", " on", " id=", "url("} {
			if strings.Contains(string(svg), bad) {
				t.Errorf("%s has %q in it", game, bad)
			}
		}
	}
}

// In the box, on the map, in the table, in the picker and in the test window.
func TestLogoPlaces(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	b := connection.Box{Server: servers.Server{ID: "valorant-mumbai", Game: "Valorant", City: "Mumbai area"}, State: connection.Good, Picked: true}
	c := &fakeConnection{status: connection.Status{On: true, Servers: []connection.Box{b}, Game: b}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	body := do(h, "GET", "/admin/connection", nil).Body.String()
	if got := strings.Count(body, string(logo("Valorant"))); got != 5 {
		t.Errorf("%d times on the page, want 5", got)
	}
}
