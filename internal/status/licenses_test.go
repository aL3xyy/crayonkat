package status

import (
	"strings"
	"testing"
)

// Everyone who has the program can read them. They name versions of what's in
// it, which are no business of a stranger who only sees the status page.
func TestLicenses(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	const link = `href="/licenses"`
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Notices: "Example License <1.0>"})
	rec := do(h, "GET", "/licenses", nil)
	if rec.Code != 200 || rec.Body.String() != "Example License <1.0>" || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("code %d, type %q, body %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if !strings.Contains(do(h, "GET", "/admin", nil).Body.String(), link) {
		t.Error("the settings have no link to them")
	}
	// A server without the dashboard has the program too.
	server := Handler(NewStore(nil), Options{Notices: "x"})
	if code := do(server, "GET", "/licenses", nil).Code; code != 200 {
		t.Errorf("without the dashboard: code %d", code)
	}
	if code := visit(server, "/licenses", "").Code; code != 404 {
		t.Errorf("a stranger: code %d", code)
	}
	h = Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, "")})
	if strings.Contains(do(h, "GET", "/admin", nil).Body.String(), link) {
		t.Error("a link to nothing")
	}
}
