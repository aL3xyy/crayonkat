package status

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/riot"
)

type fakeRiot struct {
	notices []riot.Notice
	asked   []string
}

func (f *fakeRiot) Notices(ids []string) []riot.Notice { f.asked = ids; return f.notices }

func TestRiotOnPage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	b := box(connection.Good, 40, 0)
	c := &fakeConnection{status: connection.Status{On: true, Servers: []connection.Box{b}, Game: b}}
	f := &fakeRiot{}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: c, Servers: &fakeServers{}, Riot: f})
	live := func() string { return do(h, "GET", "/admin/connection/live", nil).Body.String() }
	if body := live(); strings.Contains(body, "Message from Riot") || !slices.Equal(f.asked, []string{b.Server.ID}) {
		t.Errorf("shown without a problem, asked for %v", f.asked)
	}
	f.notices = []riot.Notice{
		{ID: 1, Region: "ap", Title: "Login <Issues>", Text: "We're on it.", Level: riot.Critical, Since: time.Now()},
		{ID: 2, Region: "ap", Title: "Patch", Planned: true},
		{ID: 3, Region: "eu", Title: "Old", Since: time.Date(2020, 3, 2, 12, 0, 0, 0, time.UTC)},
	}
	body := live()
	for _, want := range []string{"Message from Riot", "Asia Pacific on Riot", "Login &lt;Issues&gt;", "We&#39;re on it.", "Major problem", "Since Today", "Planned", "Since Mar 2, 2020", "region=ap&amp;locale"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is missing", want)
		}
	}
	// Stopped means nothing is sent.
	f.asked, c.status.On = nil, false
	if do(h, "GET", "/admin/connection", nil); f.asked != nil {
		t.Error("asks Riot while it's stopped")
	}
	if strings.Contains(do(h, "GET", "/", nil).Body.String(), "Riot") {
		t.Error("on the public page")
	}
}
