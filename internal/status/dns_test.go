package status

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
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
	typed    dns.Typed
	removed  string
	cleared  int
	err      error
}

func (f *fakeDNS) Status() dns.Status              { return f.status }
func (f *fakeDNS) Pick(id string) error            { f.picked = id; return f.err }
func (f *fakeDNS) SetMode(m dns.Mode) error        { f.mode = m; return f.err }
func (f *fakeDNS) Forget()                         { f.status.Err = nil }
func (f *fakeDNS) Compare(context.Context) error   { f.compared++; return f.err }
func (f *fakeDNS) Add(t dns.Typed) (string, error) { f.typed = t; return "my-new", f.err }
func (f *fakeDNS) Remove(id string) error          { f.removed = id; return f.err }
func (f *fakeDNS) ClearCache() error               { f.cleared++; return f.err }

func TestDNSPage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Choices: []dns.Choice{
		{ID: dns.Auto, Name: "Automatic", On: true, Timed: true, Time: 21 * time.Millisecond},
		{ID: "quad9", Name: "Quad9", Timed: true},
	}}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
	body := do(h, "GET", "/admin/dns", nil).Body.String()
	for _, want := range []string{`data-pick="auto" aria-checked="true"`, `data-pick="quad9" aria-checked="false"`, "21 ms", "No answer", "Changes apply to Ethernet"} {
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
	if body := do(h, "GET", "/admin/dns/part", nil).Body.String(); strings.Contains(body, "Click Yes") || !strings.Contains(body, "Checking that it works") {
		t.Errorf("while it's tried: %s", body)
	}
	d.status.Busy, d.status.Doing = false, ""
	d.status.Changed, d.status.Before = true, "Automatic"
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); strings.Contains(body, `data-pick="reset" disabled`) || !strings.Contains(body, "Goes back to the DNS this PC had before: Automatic") {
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
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, "Your VPN controls") || !strings.Contains(body, `aria-checked="false" disabled`) {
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
	page(`data-mode="all-udp" aria-checked="true">`, "Your VPN controls")
	page(`data-mode="https" aria-checked="false">`, `data-mode="https" aria-checked="true"`)
	page(`data-pick="quad9" aria-checked="false" disabled`, "")
	page(`Your traffic goes through <span class="cf">Cloudflare</span>`, "")
	f.status.Quiet = true
	page(`<span class="cf">Cloudflare</span> isn&#39;t responding`, "")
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

func TestOwnDNSOnPage(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Mode: dns.OnlyHTTPS, Modes: []dns.Mode{dns.Off, dns.OnlyHTTPS}, Choices: []dns.Choice{
		{ID: "google", Name: "Google", On: true, Addrs: []netip.Addr{netip.MustParseAddr("8.8.8.8")}},
		{ID: "my-a", Name: `<b>Home</b>`, Saved: true, Home: true, NoIPv6: true, Addrs: []netip.Addr{netip.MustParseAddr("192.168.1.3")}},
	}}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
	body := do(h, "GET", "/admin/dns", nil).Body.String()
	for _, want := range []string{`data-pick="my-a"`, `data-remove="my-a"`, "&lt;b&gt;Home&lt;/b&gt;", "Only works on the network it belongs to", "Not encrypted", "also asks your router", `id="dns-clear"`, `name="v6b"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	if strings.Contains(body, `data-remove="google"`) {
		t.Error("a built-in one can be removed")
	}
	d.status.Mode = dns.Off
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); strings.Contains(body, "Not encrypted") {
		t.Error("nothing is encrypted, so there's nothing to lose")
	}

	form := url.Values{"name": {"Work"}, "v4": {"10.0.0.1"}, "v4b": {"10.0.0.2"}, "v6": {"fd00::1"}, "v6b": {"fd00::2"}}
	r := do(h, "POST", "/admin/dns/own", form)
	if r.Code != 200 || d.typed != (dns.Typed{Name: "Work", V4: "10.0.0.1", V4b: "10.0.0.2", V6: "fd00::1", V6b: "fd00::2"}) || !strings.Contains(r.Body.String(), `data-new="my-new"`) || strings.Contains(r.Body.String(), "10.0.0.1") {
		t.Errorf("%d, saved %+v: %s", r.Code, d.typed, r.Body)
	}
	// What's typed in stays, with the reason next to the field.
	d.err = dns.Wrong{"v4": "that isn't an IPv4 address"}
	r = do(h, "POST", "/admin/dns/own", form)
	for _, want := range []string{"That isn&#39;t an IPv4 address.", `value="10.0.0.1"`, `value="Work"`, `aria-invalid="true"`} {
		if r.Code != 422 || !strings.Contains(r.Body.String(), want) {
			t.Errorf("%d, no %q in %s", r.Code, want, r.Body)
		}
	}
	d.err = errors.New("the disk is full")
	if r := do(h, "POST", "/admin/dns/own", form); r.Code != 422 || !strings.Contains(r.Body.String(), "The disk is full.") {
		t.Errorf("%d: %s", r.Code, r.Body)
	}
	d.err = nil
	do(h, "POST", "/admin/dns/own/remove", url.Values{"id": {"my-a"}})
	do(h, "POST", "/admin/dns/clear", nil)
	if d.removed != "my-a" || d.cleared != 1 {
		t.Errorf("removed %q, cleared %d times", d.removed, d.cleared)
	}
	d.status.Note = "It works, but there's no answer from 192.168.1.4."
	if body := do(h, "GET", "/admin/dns/part", nil).Body.String(); !strings.Contains(body, "no answer from 192.168.1.4.") {
		t.Errorf("the note is missing: %s", body)
	}
}

// google is the name in its colors, one for each letter.
const google = `<span class="goog"><i>G</i><i>o</i><i>o</i><i>g</i><i>l</i><i>e</i></span>`

// The headline names who answers, if it's one everybody knows.
func TestDNSHeadline(t *testing.T) {
	for _, tt := range []struct {
		id, name string
		mode     dns.Mode
		saved    bool
		want     string
	}{
		{"google", "Google", dns.OnlyTLS, false, "Your encrypted DNS goes through " + google},
		{"google", "Google", dns.Off, false, "Your DNS goes through " + google},
		{"quad9", "Quad9", dns.OnlyHTTPS, false, `Your encrypted DNS goes through <span class="quad">Quad9</span>`},
		{"cloudflare", "Cloudflare", dns.Off, false, `Your DNS goes through <span class="cf">Cloudflare</span>`},
		{dns.Auto, "Automatic", dns.Off, false, "Your DNS isn&#39;t encrypted"},
		{"my-a", "My Google", dns.Off, true, "Your DNS isn&#39;t encrypted"},
	} {
		m, _, _ := newTestMonitors(t)
		d := &fakeDNS{status: dns.Status{Card: "Ethernet", Mode: tt.mode, Choices: []dns.Choice{{ID: "other", Name: "Other"}, {ID: tt.id, Name: tt.name, On: true, Saved: tt.saved}}}}
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
		body := do(h, "GET", "/admin/dns", nil).Body.String()
		if want := `<h1 id="dns-head">` + tt.want + `</h1>`; !strings.Contains(body, want) {
			t.Errorf("%s, %s: no %s", tt.id, tt.mode, want)
		}
		if tt.mode == dns.Off && !strings.Contains(body, "provider can see which sites you look up") {
			t.Errorf("%s: doesn't say that it isn't encrypted", tt.id)
		}
	}
}

func TestDNSTiles(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Mode: dns.OnlyTLS, Modes: []dns.Mode{dns.Off, dns.OnlyHTTPS, dns.OnlyTLS}, Choices: []dns.Choice{
		{ID: dns.Auto, Name: "Automatic"}, {ID: "cloudflare", Name: "Cloudflare", On: true}, {ID: "google", Name: "Google"}, {ID: "quad9", Name: "Quad9"},
		{ID: "my-a", Name: "My Cloudflare <3", Saved: true},
	}}}
	f := &fakeTunnel{status: tunnel.Status{State: tunnel.Off}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d, Tunnel: f})
	body := do(h, "GET", "/admin/dns/part", nil).Body.String()
	// Eight modes in five tiles, and only the one with TLS is on.
	if n := strings.Count(body, `class="tile mode`); n != 5 {
		t.Errorf("%d tiles for the modes, want 5", n)
	}
	if n := strings.Count(body, `class="tile mode on"`); n != 1 {
		t.Errorf("%d of them on, want 1", n)
	}
	if n := strings.Count(body, "data-mode="); n != 8 {
		t.Errorf("%d modes, want 8", n)
	}
	for _, want := range []string{`class="logo cloudflare"`, `class="logo google"`, `class="logo quad9"`, `<b><span class="cf">Cloudflare</span></b>`, `sends it through <span class="cf">Cloudflare</span>`, "<b>My Cloudflare &lt;3</b>", `id="dns-new"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	f.status = tunnel.Status{State: tunnel.On, Mode: tunnel.AllUDP}
	if body := do(h, "GET", "/admin/dns", nil).Body.String(); !strings.Contains(body, `<h1 id="dns-head">Your traffic goes through <span class="cf">Cloudflare</span></h1>`) {
		t.Error("the headline isn't colored")
	}
}

func TestColorBrands(t *testing.T) {
	if got := colorBrands(`<i>Google or Quad9`); got != `&lt;i&gt;`+google+` or <span class="quad">Quad9</span>` {
		t.Error(got)
	}
	if got := colorBrands(`<i>Cloudflare's & Cloudflare`); got != `&lt;i&gt;<span class="cf">Cloudflare</span>&#39;s &amp; <span class="cf">Cloudflare</span>` {
		t.Error(got)
	}
}

// Without internet there's no adapter to change, but a DNS can still be saved.
func TestDNSPageOffline(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Err: errors.New("no internet connection, so there's no DNS to change")}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
	body := do(h, "GET", "/admin/dns", nil).Body.String()
	if !strings.Contains(body, `id="dns-new"`) || !strings.Contains(body, "No internet connection") {
		t.Error("no way to add one, or no reason")
	}
	if strings.Contains(body, `id="dns-compare"`) || strings.Contains(body, "Only for ,") {
		t.Error("nothing to compare")
	}
}

// The whole tile is one button on the screen, but not for a screen reader.
func TestDNSTilesAreDescribed(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	d := &fakeDNS{status: dns.Status{Card: "Ethernet", Modes: []dns.Mode{dns.Off, dns.OnlyHTTPS}, Choices: []dns.Choice{{ID: "google", Name: "Google", Timed: true, Time: 12 * time.Millisecond, Fastest: true}}}}
	h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), DNS: d})
	body := do(h, "GET", "/admin/dns/part", nil).Body.String()
	ids := regexp.MustCompile(`aria-describedby="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(ids) != 3 {
		t.Errorf("%d described, want 3", len(ids))
	}
	for _, list := range ids {
		for id := range strings.FieldsSeq(list[1]) {
			if strings.Count(body, `id="`+id+`"`) != 1 {
				t.Errorf("nothing, or more than one, is %q", id)
			}
		}
	}
	if !strings.Contains(body, `aria-describedby="dns-i-google dns-t-google"`) {
		t.Error("the time isn't read out")
	}
}

// Someone picks a mode because they feel unsafe on a WiFi, so what it can't do
// comes before the modes and not somewhere below.
func TestDNSPageSaysWhatWiFiCanDo(t *testing.T) {
	m, _, _ := newTestMonitors(t)
	page := func(o Options) string {
		o.Monitors, o.Alerts, o.DNS = m, newTestControl(t, ""), &fakeDNS{}
		return do(Handler(NewStore(nil), o), "GET", "/admin/dns", nil).Body.String()
	}
	body := page(Options{Tunnel: &fakeTunnel{}})
	note, modes := strings.Index(body, "On WiFi you don't trust"), strings.Index(body, `data-mode="`)
	if note < 0 || modes < 0 || note > modes {
		t.Errorf("the note is at %d and the modes at %d, want it before them", note, modes)
	}
	if !strings.Contains(body, "see which sites you visit") {
		t.Error("doesn't say what can happen")
	}
	// Without the traffic modes there's nothing to say.
	if strings.Contains(page(Options{}), "On WiFi you don't trust") {
		t.Error("shown without the modes it's about")
	}
}
