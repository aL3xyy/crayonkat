package status

import (
	"regexp"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// A theme needs its button and its colors, or the click does nothing.
func TestLooks(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	body := do(Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, "")}), "GET", "/admin", nil).Body.String()
	for _, l := range looks {
		if !strings.Contains(body, `data-set-look="`+l.ID+`"`) || !strings.Contains(body, "[data-look="+l.ID+"]{") {
			t.Errorf("%s has no button or no colors", l.Name)
		}
	}
	for _, c := range colors {
		// The page only takes this form back from its storage.
		if !regexp.MustCompile("^#[0-9a-f]{6}$").MatchString(c.Hex) || !strings.Contains(body, `style="--c:`+c.Hex+`"`) {
			t.Errorf("%s: %s isn't on the page", c.Name, c.Hex)
		}
	}
}

// People can pick any accent. A state must never be drawn in it.
func TestStatesKeepTheirColors(t *testing.T) {
	base, err := templateFiles.ReadFile("base.html")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(base), "\n") {
		if regexp.MustCompile(`(^|[ ,])\.(kw|st|b)-(up|down|degraded)|--(up|down|slow):|\.btn-danger|\.toast\.bad`).MatchString(line) && strings.Contains(line, "accent") {
			t.Errorf("base.html:%d: a state in the accent color: %s", i+1, line)
		}
	}
}

func TestGamingCat(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	c := &fakeConnection{status: connection.Status{On: true}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}})
	if !strings.Contains(do(h, "GET", "/admin/connection/live", nil).Body.String(), `class="cat cat-play"`) {
		t.Error("the cat isn't playing")
	}
	if strings.Contains(do(h, "GET", "/", nil).Body.String(), `class="cat cat-play"`) {
		t.Error("the gaming cat is on the status page")
	}
}
