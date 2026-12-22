package status

import (
	"regexp"
	"strings"
	"testing"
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
