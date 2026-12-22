package status

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type fakeBackground struct{ on bool }

func (f *fakeBackground) On() bool            { return f.on }
func (f *fakeBackground) SetOn(on bool) error { f.on = on; return nil }

func TestBackgroundSwitch(t *testing.T) {
	server := func(b Background) http.Handler {
		m, _, _ := newTestMonitors(t)
		return Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Background: b})
	}
	b := &fakeBackground{on: true}
	h := server(b)
	if body := do(h, "GET", "/admin", nil).Body.String(); !strings.Contains(body, `aria-label="Keep running when closed" name="on" value="0"`) {
		t.Error("no switch to turn it off")
	}
	rec := do(h, "POST", "/admin/background", url.Values{"on": {"0"}, "back": {"/admin/alerts"}})
	if b.on || rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/alerts" {
		t.Errorf("turned off: on %v, code %d, to %q", b.on, rec.Code, rec.Header().Get("Location"))
	}
	if body := do(h, "GET", "/admin", nil).Body.String(); !strings.Contains(body, `aria-label="Keep running when closed" name="on" value="1"`) {
		t.Error("no switch to turn it on again")
	}
	// On a server there's no window to close.
	h = server(nil)
	if strings.Contains(do(h, "GET", "/admin", nil).Body.String(), "Keep running") {
		t.Error("a switch without a window")
	}
	if rec := do(h, "POST", "/admin/background", url.Values{"on": {"1"}}); rec.Code != http.StatusNotFound {
		t.Errorf("without a window: code %d", rec.Code)
	}
}
