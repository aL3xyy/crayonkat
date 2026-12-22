package status

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/dns"
	"github.com/aL3xyy/crayonkat/internal/tunnel"
)

type fakeDNS struct {
	status   dns.Status
	picked   string
	mode     dns.Mode
	compared int
	err      error
}

func (f *fakeDNS) Status() dns.Status            { return f.status }
func (f *fakeDNS) Pick(id string) error          { f.picked = id; return f.err }
func (f *fakeDNS) SetMode(m dns.Mode) error      { f.mode = m; return f.err }
func (f *fakeDNS) Forget()                       { f.status.Err = nil }
func (f *fakeDNS) Compare(context.Context) error { f.compared++; return f.err }

func TestDNSPage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Choices: []dns.Choice{
		{ID: dns.Auto, Name: "Automatic", On: true, Timed: true, Time: 21 * time.Millisecond},
		{ID: "quad9", Name: "Quad9", Timed: true},
	}}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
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
	d.status.Modes, d.status.Mode = []dns.Mode{dns.Off, dns.OnlyHTTPS, dns.OnlyTLS}, dns.OnlyHTTPS
	body = do(h, "GET", "/admin/dns", nil).Body.String()
	for _, want := range []string{"Your DNS is encrypted", "DNS only (HTTPS)", `data-mode="https" aria-checked="true"`, `data-mode="off" aria-checked="false">`, `data-mode="tls"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	do(h, "POST", "/admin/dns", url.Values{"mode": {"tls"}})
	if d.mode != dns.OnlyTLS || d.picked != "quad9" {
		t.Errorf("mode %q, picked %q", d.mode, d.picked)
	}
	d.status.Busy, d.status.Doing = true, dns.Trying
	if body := do(h, "GET", "/admin/dns/part", nil).Body.String(); strings.Contains(body, "Click Yes") || !strings.Contains(body, "Trying") {
		t.Errorf("while it's tried: %s", body)
	}
	d.status.Busy, d.status.Doing = false, ""
	d.status.Changed, d.status.Before = true, "Automatic"
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); strings.Contains(body, `data-pick="reset" disabled`) || !strings.Contains(body, "Back to what this PC had: Automatic") {
		t.Errorf("no way back: %s", body)
	}
	d.err = errors.New("it went wrong")
	if body := do(h, "POST", "/admin/dns", url.Values{"pick": {"auto"}}).Body.String(); !strings.Contains(body, "It went wrong.") {
		t.Errorf("the reason is missing: %s", body)
	}
	d.status.Busy, d.status.Doing = true, dns.Asking
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, "data-busy") || !strings.Contains(body, "Click Yes") {
		t.Errorf("busy: %s", body)
	}

	d.err, d.status.Busy, d.status.Doing, d.status.Locked = nil, false, "", dns.ErrTunnel
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, "Your VPN picks") || !strings.Contains(body, `aria-checked="false" disabled`) {
		t.Errorf("with a VPN: %s", body)
	}

	h = Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, "")})
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, "works on Windows") || strings.Contains(body, "data-mode") {
		t.Errorf("where it can't be changed: %s", body)
	}
}

type fakeTunnel struct {
	status   tunnel.Status
	mode     tunnel.Mode
	accepted bool
	stopped  bool
	err      error
}

func (f *fakeTunnel) Status() tunnel.Status { return f.status }
func (f *fakeTunnel) SetMode(m tunnel.Mode, accept bool) error {
	f.mode, f.accepted = m, accept
	return f.err
}
func (f *fakeTunnel) Forget()                { f.status.Err = nil }
func (f *fakeTunnel) Stop(then func() error) { f.stopped = true; _ = then() }

func TestTunnelModes(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Modes: []dns.Mode{dns.Off, dns.OnlyHTTPS}, Mode: dns.OnlyHTTPS, Choices: []dns.Choice{{ID: "quad9", Name: "Quad9"}}}}
	f := &fakeTunnel{status: tunnel.Status{State: tunnel.Off}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d, Tunnel: f})
	page := func(want, not string) {
		t.Helper()
		body := do(h, "GET", "/admin/dns", nil).Body.String()
		if !strings.Contains(body, want) || not != "" && strings.Contains(body, not) {
			t.Errorf("want %q and not %q in %s", want, not, body)
		}
	}
	for _, name := range []string{"Traffic and DNS (UDP)", "Traffic and DNS (TLS)", "Traffic and DNS (HTTPS)", "Traffic only", "Local proxy"} {
		page(name, "")
	}
	page(`data-mode="https" aria-checked="true"`, "")

	// The first time it says what this is, before anything happens.
	f.err = tunnel.ErrTerms
	body := do(h, "POST", "/admin/dns", url.Values{"mode": {"all-udp"}}).Body.String()
	if !strings.Contains(body, "https://www.cloudflare.com/application/terms/") || !strings.Contains(body, `data-accept="all-udp"`) || f.accepted {
		t.Errorf("no question about the terms: %s", body)
	}
	f.err = nil
	do(h, "POST", "/admin/dns", url.Values{"mode": {"all-udp"}, "accept": {"1"}})
	if f.mode != tunnel.AllUDP || !f.accepted || d.mode != "" {
		t.Errorf("mode %q, accepted %v, DNS %q", f.mode, f.accepted, d.mode)
	}

	f.status = tunnel.Status{State: tunnel.Connecting, Mode: tunnel.AllUDP, Accepted: true}
	page("data-busy", "")
	// Windows' own DNS setting is locked by our tunnel, but the modes aren't.
	f.status.State, d.status.Locked = tunnel.On, dns.ErrTunnel
	page(`data-mode="all-udp" aria-checked="true">`, "Your VPN picks")
	page(`data-mode="https" aria-checked="false">`, `data-mode="https" aria-checked="true"`)
	page(`data-pick="quad9" aria-checked="false" disabled`, "")
	page("Your traffic goes through Cloudflare", "")
	f.status.Quiet = true
	page("Cloudflare doesn&#39;t answer", "")
	f.status = tunnel.Status{State: tunnel.On, Mode: tunnel.Proxy, Accepted: true}
	page("127.0.0.1:40000", "")

	// Another mode ends the tunnel first.
	do(h, "POST", "/admin/dns", url.Values{"mode": {"off"}})
	if !f.stopped || d.mode != dns.Off {
		t.Errorf("stopped %v, DNS %q", f.stopped, d.mode)
	}
	// What went wrong with one thing doesn't stay when another one worked.
	f.status = tunnel.Status{State: tunnel.Off, Err: errors.New("the tunnel failed")}
	page("The tunnel failed", "")
	do(h, "POST", "/admin/dns", url.Values{"mode": {"https"}})
	page("DNS server", "The tunnel failed")
	d.status.Err = errors.New("the DNS failed")
	page("The DNS failed", "")
	f.status = tunnel.Status{State: tunnel.On, Mode: tunnel.Proxy} // The DNS can be picked next to it.
	page("The DNS failed", "")
	do(h, "POST", "/admin/dns", url.Values{"mode": {"all-udp"}})
	f.status = tunnel.Status{State: tunnel.Off, Err: errors.New("the tunnel failed")}
	page("The tunnel failed", "The DNS failed")
	// With someone else's VPN nothing can be picked.
	f.status = tunnel.Status{State: tunnel.Off}
	page(`data-mode="all-udp" aria-checked="false" disabled`, "")
}
