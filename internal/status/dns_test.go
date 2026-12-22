package status

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/dns"
)

type fakeDNS struct {
	status   dns.Status
	picked   string
	compared int
	err      error
}

func (f *fakeDNS) Status() dns.Status            { return f.status }
func (f *fakeDNS) Pick(id string) error          { f.picked = id; return f.err }
func (f *fakeDNS) Compare(context.Context) error { f.compared++; return f.err }

func TestDNSSection(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Choices: []dns.Choice{
		{ID: dns.Auto, Name: "Automatic", On: true, Timed: true, Time: 21 * time.Millisecond},
		{ID: "quad9", Name: "Quad9", Timed: true},
	}}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
	if !strings.Contains(do(h, "GET", "/admin", nil).Body.String(), `data-pane="dns"`) {
		t.Error("no DNS section in the settings")
	}
	body := do(h, "GET", "/admin/dns", nil).Body.String()
	for _, want := range []string{`data-pick="auto" aria-checked="true"`, `data-pick="quad9" aria-checked="false"`, "21 ms", "No answer", "Only for Ethernet"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	if d.compared > 0 {
		t.Error("looking at it asked the internet")
	}
	do(h, "POST", "/admin/dns", url.Values{"pick": {"quad9"}})
	do(h, "POST", "/admin/dns/compare", nil)
	if d.picked != "quad9" || d.compared != 1 {
		t.Errorf("picked %q, compared %d times", d.picked, d.compared)
	}
	if !strings.Contains(do(h, "GET", "/admin/dns", nil).Body.String(), `data-pick="reset" disabled`) {
		t.Error("something to reset, though nothing was changed")
	}
	d.status.Changed, d.status.Before = true, "Automatic"
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); strings.Contains(body, `data-pick="reset" disabled`) || !strings.Contains(body, "Back to what this PC had: Automatic") {
		t.Errorf("no way back: %s", body)
	}
	d.err = errors.New("it went wrong")
	if body := do(h, "POST", "/admin/dns", url.Values{"pick": {"auto"}}).Body.String(); !strings.Contains(body, "It went wrong.") {
		t.Errorf("the reason is missing: %s", body)
	}
	d.status.Busy = true
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, "data-busy") || !strings.Contains(body, "Click Yes") {
		t.Errorf("busy: %s", body)
	}

	d.err, d.status.Busy, d.status.Locked = nil, false, dns.ErrTunnel
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, "Your VPN picks") || !strings.Contains(body, `aria-checked="false" disabled`) {
		t.Errorf("with a VPN: %s", body)
	}

	h = Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, "")})
	if strings.Contains(do(h, "GET", "/admin", nil).Body.String(), `data-pane="dns"`) || do(h, "GET", "/admin/dns", nil).Code != http.StatusNotFound {
		t.Error("a DNS section where it can't be changed")
	}
}
