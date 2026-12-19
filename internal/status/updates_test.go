package status

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/update"
)

// fakeUpdates stands in for update.Watcher.
type fakeUpdates struct {
	found update.Release
	on    bool
}

func (f *fakeUpdates) Found() (update.Release, bool) {
	return f.found, f.on && f.found.Version != ""
}
func (f *fakeUpdates) On() bool { return f.on }
func (f *fakeUpdates) SetOn(on bool) error {
	f.on = on
	return nil
}

func updateServer(t *testing.T, u Updates) http.Handler {
	t.Helper()
	m, _, _ := newTestMonitors(t)
	return Handler(NewStore(nil), Options{Monitors: m, Updates: u})
}

func TestUpdateNotice(t *testing.T) {
	newer := update.Release{Version: "v0.1.1", URL: "https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1"}
	tests := []struct {
		name     string
		updates  Updates
		want     []string
		dontWant []string
	}{
		{name: "newer one out", updates: &fakeUpdates{found: newer, on: true},
			want: []string{"v0.1.1 is out", `href="https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1"`, "Stop looking for updates"}},
		{name: "up to date", updates: &fakeUpdates{on: true},
			want: []string{"Stop looking for updates"}, dontWant: []string{" is out"}},
		{name: "turned off", updates: &fakeUpdates{found: newer},
			want: []string{"Look for updates every 6 hours"}, dontWant: []string{" is out"}},
		// A build between tags never looks, so there's nothing to switch.
		{name: "not a release", updates: nil,
			dontWant: []string{" is out", "for updates"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := do(updateServer(t, tt.updates), "GET", "/admin", nil).Body.String()
			for _, w := range tt.want {
				if !strings.Contains(body, w) {
					t.Errorf("dashboard is missing %q", w)
				}
			}
			for _, w := range tt.dontWant {
				if strings.Contains(body, w) {
					t.Errorf("dashboard shows %q", w)
				}
			}
		})
	}
}

// Strangers can see the status page, and an old version tells them which
// bugs to try.
func TestUpdateNoticeNotOnStatusPage(t *testing.T) {
	u := &fakeUpdates{found: update.Release{Version: "v0.1.1", URL: "https://example.com"}, on: true}
	if body := do(updateServer(t, u), "GET", "/", nil).Body.String(); strings.Contains(body, "v0.1.1") {
		t.Error("the status page shows the update")
	}
}

func TestUpdateSwitch(t *testing.T) {
	u := &fakeUpdates{on: true}
	h := updateServer(t, u)

	rec := do(h, "POST", "/admin/updates", url.Values{"on": {"0"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("off = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if u.on {
		t.Error("still on")
	}
	do(h, "POST", "/admin/updates", url.Values{"on": {"1"}})
	if !u.on {
		t.Error("still off")
	}
	// Without a watcher there's no switch to flip.
	if rec := do(updateServer(t, nil), "POST", "/admin/updates", url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("no watcher = %d, want 404", rec.Code)
	}
}
