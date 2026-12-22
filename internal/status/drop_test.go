package status

import (
	"regexp"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// The form's dropdowns are drawn over real selects, which still hold the value.
// Every type has its own icon.
func TestFormDropdowns(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{}, Servers: &fakeServers{}})
	body := do(h, "GET", "/admin/new", nil).Body.String()
	for _, name := range []string{"kind", "interval"} {
		if !strings.Contains(body, `<select id="`+name+`" name="`+name+`" data-drop`) {
			t.Errorf("%s has no dropdown", name)
		}
	}
	// The servers are split by game, and each game brings its logo.
	if !strings.Contains(body, `<select id="server" name="server" data-by-game`) || !strings.Contains(body, `<i data-game="Valorant">`+string(logo("Valorant"))) {
		t.Error("the servers have no dropdown, or a game no logo")
	}
	// Nothing is pinged before Start, and then the form says why there are none.
	const why = "Press Start on the Connection page"
	if !strings.Contains(body, why) || strings.Contains(body, "data-smooth") {
		t.Error("measuring is off, but the form wants to ping")
	}
	h = Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: connection.Status{On: true}}, Servers: &fakeServers{}})
	if on := do(h, "GET", "/admin/new", nil).Body.String(); strings.Contains(on, why) || !strings.Contains(on, `data-smooth="70" data-playable="120"`) {
		t.Error("measuring is on, but the form doesn't ping")
	}
	icons := regexp.MustCompile(`(?s)var icons=\{(.*?)\n  \}`).FindString(body)
	seen := map[string]bool{}
	for _, k := range append(kindOptions(""), option{Value: "game"}) {
		icon := regexp.MustCompile(k.Value + `:'([^']+)'`).FindStringSubmatch(icons)
		if icon == nil {
			t.Errorf("%s has no icon", k.Value)
			continue
		}
		if seen[icon[1]] {
			t.Errorf("%s has the icon of another type", k.Value)
		}
		seen[icon[1]] = true
	}
}
