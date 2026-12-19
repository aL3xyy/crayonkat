package status

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/update"
)

// fakeUpdates stands in for update.Watcher.
type fakeUpdates struct {
	status update.Status
	checks int
}

func (f *fakeUpdates) Status() update.Status { return f.status }
func (f *fakeUpdates) SetOn(on bool) error {
	f.status.On = on
	return nil
}
func (f *fakeUpdates) CheckNow(context.Context) error {
	f.checks++
	return f.status.Err
}

func updateServer(t *testing.T, u Updates) http.Handler {
	t.Helper()
	m, _, _ := newTestMonitors(t)
	return Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Updates: u})
}

func TestSettingsMenu(t *testing.T) {
	newer := update.Release{Version: "v0.1.1", URL: "https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1"}
	checked := time.Now().Add(-3 * time.Minute)
	tests := []struct {
		name     string
		updates  Updates
		want     []string
		dontWant []string
	}{
		{name: "newer one out", updates: &fakeUpdates{status: update.Status{On: true, Found: newer, Checked: checked}},
			want: []string{"v0.1.1 is out", `href="https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1"`,
				`aria-checked="true"`, "Check now", `data-version="v0.1.1"`, `class="gear-dot"`}},
		{name: "up to date", updates: &fakeUpdates{status: update.Status{On: true, Checked: checked}},
			want: []string{"Up to date · checked 3m ago", `aria-checked="true"`}, dontWant: []string{" is out", "<dialog", `class="gear-dot"`}},
		{name: "turned off", updates: &fakeUpdates{status: update.Status{}},
			want: []string{`aria-checked="false"`, "Off · Check now still works", "Check now"}},
		{name: "no internet", updates: &fakeUpdates{status: update.Status{On: true, Checked: checked, Err: fmt.Errorf("dial tcp: no such host")}},
			want: []string{"Couldn&#39;t check · 3m ago"}, dontWant: []string{"no such host"}},
		// A fake list is worth saying out loud, not just "couldn't check".
		{name: "bad signature", updates: &fakeUpdates{status: update.Status{On: true, Checked: checked, Err: fmt.Errorf("check: %w", update.ErrSignature)}},
			want: []string{"failed its signature check"}},
		// A build between tags never looks, so there's nothing to switch.
		{name: "not a release", updates: nil,
			want: []string{"This version doesn't look for updates"}, dontWant: []string{"Check now", "role=\"switch\"", "<dialog"}},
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

// The gear is on every dashboard page, and comes back to the page it was
// used on.
func TestSettingsOnEveryDashboardPage(t *testing.T) {
	h := updateServer(t, &fakeUpdates{status: update.Status{On: true}})
	for _, path := range []string{"/admin", "/admin/new", "/admin/alerts"} {
		body := do(h, "GET", path, nil).Body.String()
		if !strings.Contains(body, `id="settings"`) {
			t.Errorf("%s has no settings menu", path)
		}
		if !strings.Contains(body, `name="back" value="`+path+`"`) {
			t.Errorf("%s doesn't come back to itself", path)
		}
	}
}

// Strangers can see the status page: no settings, and no version, which
// tells them which bugs to try.
func TestSettingsNotOnStatusPage(t *testing.T) {
	u := &fakeUpdates{status: update.Status{On: true, Found: update.Release{Version: "v0.1.1", URL: "https://example.com"}}}
	body := do(updateServer(t, u), "GET", "/", nil).Body.String()
	if strings.Contains(body, "v0.1.1") || strings.Contains(body, `id="settings"`) {
		t.Error("the status page shows the settings or the update")
	}
}

func TestUpdateSwitch(t *testing.T) {
	u := &fakeUpdates{status: update.Status{On: true}}
	h := updateServer(t, u)

	rec := do(h, "POST", "/admin/updates", url.Values{"on": {"0"}, "back": {"/admin/alerts"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/alerts" {
		t.Fatalf("off = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if u.status.On {
		t.Error("still on")
	}
	do(h, "POST", "/admin/updates", url.Values{"on": {"1"}})
	if !u.status.On {
		t.Error("still off")
	}
	// Without a watcher there's no switch to flip.
	if rec := do(updateServer(t, nil), "POST", "/admin/updates", url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("no watcher = %d, want 404", rec.Code)
	}
}

func TestCheckNow(t *testing.T) {
	u := &fakeUpdates{}
	h := updateServer(t, u)
	rec := do(h, "POST", "/admin/updates/check", url.Values{"back": {"/admin/new"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/new" {
		t.Fatalf("check = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if u.checks != 1 {
		t.Errorf("looked %d times, want 1", u.checks)
	}
	// A failed look still goes back: the menu says what went wrong.
	u.status.Err = fmt.Errorf("no internet")
	if rec := do(h, "POST", "/admin/updates/check", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("failed look = %d, want 303", rec.Code)
	}
	if rec := do(updateServer(t, nil), "POST", "/admin/updates/check", nil); rec.Code != http.StatusNotFound {
		t.Errorf("no watcher = %d, want 404", rec.Code)
	}
}

// Back only ever goes to a dashboard page here, never to another site.
func TestBackStaysHere(t *testing.T) {
	h := updateServer(t, &fakeUpdates{})
	for back, want := range map[string]string{
		"/admin/alerts":        "/admin/alerts",
		"/admin":               "/admin",
		"":                     "/admin",
		"https://evil.example": "/admin",
		"//evil.example":       "/admin",
		"/administrator":       "/admin",
		"/":                    "/admin",
	} {
		rec := do(h, "POST", "/admin/updates/check", url.Values{"back": {back}})
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("back %q went to %q, want %q", back, got, want)
		}
	}
}
