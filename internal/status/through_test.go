package status

import (
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

func TestVPNName(t *testing.T) {
	tests := []struct {
		adapter string
		tunnel  bool
		want    string
	}{
		{"Cloudflare WARP Interface Tunnel", true, "Cloudflare WARP"}, // From a real PC.
		{"WireGuard Tunnel", true, "WireGuard"},
		{"NordLynx Tunnel", true, "NordVPN"},
		{"Tailscale Tunnel", true, "Tailscale"},
		{"Some New Tunnel", true, "Some New Tunnel"},
		{"", true, ""},                          // No network, but the tunnel is still there.
		{"TAP-Windows Adapter V9", false, "On"}, // With a router it doesn't count as a tunnel.
		{"Realtek Gaming 2.5GbE Family Controller", false, ""},
		{"Hyper-V Virtual Ethernet Adapter", false, ""},
		{"", false, ""},
	}
	for _, tt := range tests {
		if got := vpnName(tt.adapter, tt.tunnel); got != tt.want {
			t.Errorf("%q, tunnel %v: %q, want %q", tt.adapter, tt.tunnel, got, tt.want)
		}
	}
}

func TestDNSName(t *testing.T) {
	tests := []struct {
		dns    string
		tunnel bool
		want   string
	}{
		{"", false, ""},
		{"1.1.1.1 1.0.0.1", false, "Cloudflare"},
		{"1.1.1.2", false, "Cloudflare"}, // Blocks malware.
		{"2606:4700:4700::1111", false, "Cloudflare"},
		{"127.0.2.2 127.0.2.3", true, "Cloudflare"}, // The WARP app.
		{"8.8.8.8 8.8.4.4", false, "Google"},
		{"2001:4860:4860::8888", false, "Google"},
		{"1.1.1.1 8.8.8.8", false, "Cloudflare and Google"},
		{"192.168.1.1 8.8.8.8", false, "Your router and Google"},
		{"1.1.1.1 fe80::1", false, "Cloudflare and your router"},
		{"2001:db8:1:2::c0a8:101 192.168.1.1", false, "Your router"}, // Its own IPv6 address.
		{"2001:db8:1:2::c0a8:101 1.1.1.1", false, "Cloudflare and another"},
		{"9.9.9.9", false, "Quad9"},
		{"208.67.222.222", false, "OpenDNS"},
		{"94.140.14.14", false, "AdGuard"},
		{"192.168.1.1", false, "Your router"},
		{"fe80::1%6", false, "Your router"},
		{"192.168.1.53", false, "Home network"},
		{"10.2.0.1", true, "Your VPN"},
		{"127.0.0.1", false, "This computer"},
		{"203.0.113.7", false, "203.0.113.7"},
		{"fec0:0:0:ffff::1 fec0:0:0:ffff::2", false, ""},
	}
	for _, tt := range tests {
		var dns []netip.Addr
		for _, s := range strings.Fields(tt.dns) {
			dns = append(dns, netip.MustParseAddr(s))
		}
		if got := dnsName(dns, netip.MustParseAddr("192.168.1.1"), tt.tunnel); got != tt.want {
			t.Errorf("%q, tunnel %v: %q, want %q", tt.dns, tt.tunnel, got, tt.want)
		}
	}
}

func TestThroughOnThePage(t *testing.T) {
	page := func(s connection.Status) string {
		s.On, s.Router, s.Internet = true, box(connection.Good, 1, 0), box(connection.Good, 24, 0)
		m, _, _ := newTestMonitors(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: s}})
		_, after, ok := strings.Cut(do(h, "GET", "/admin/connection", nil).Body.String(), `id="internet-by"`)
		if !ok {
			t.Fatal("no VPN and DNS in the internet box")
		}
		line, _, _ := strings.Cut(after, `id="vacant"`)
		return line
	}
	googleDNS := []netip.Addr{netip.MustParseAddr("8.8.8.8")}
	if got := page(connection.Status{Tunnel: true, Adapter: "<b>Cloudflare", DNS: googleDNS}); !strings.Contains(got, `title="Cloudflare WARP"`) || !strings.Contains(got, google) {
		t.Errorf("with a VPN: %s", got)
	}
	// In the company's color, but not in the tooltip, where the tags would show.
	orange := `<span class="cf">Cloudflare</span>`
	cloudflare := []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	got := page(connection.Status{Tunnel: true, Adapter: "Cloudflare", DNS: cloudflare})
	for _, want := range []string{`<b title="Cloudflare WARP">` + orange + ` WARP</b>`, `<b title="Cloudflare">` + orange + `</b>`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if got := page(connection.Status{Tunnel: true, Adapter: "<i>New"}); strings.Contains(got, "<i>") {
		t.Errorf("not escaped: %s", got)
	}
	if got := page(connection.Status{Adapter: "Realtek", DNS: googleDNS}); strings.Contains(got, "VPN") || !strings.Contains(got, google) {
		t.Errorf("without a VPN: %s", got)
	}
	if got := page(connection.Status{}); strings.Contains(got, "<b") {
		t.Errorf("nothing known: %q", got)
	}
}

type fakeNear struct {
	city  string
	asked int
}

func (f *fakeNear) City(string) string { f.asked++; return f.city }

func TestWhoAnswersThePings(t *testing.T) {
	const orange = `<span class="cf">Cloudflare</span>`
	for _, tt := range []struct {
		addr, city string
		want       string
		asks       bool
	}{
		{"1.1.1.1", "Frankfurt", `<span>Ping to</span><span class="to"><b title="Cloudflare, Frankfurt">` + orange + `, Frankfurt</b>`, true},
		{"1.1.1.1", "", `<span>Ping to</span><span class="to"><b title="Cloudflare">` + orange + `</b>`, true},       // Not known yet.
		{"8.8.8.8", "Frankfurt", `<span>Ping to</span><span class="to"><b title="Google">` + google + `</b>`, false}, // Cloudflare's city says nothing about it.
	} {
		s := connection.Status{On: true, Router: box(connection.Good, 1, 0), Internet: box(connection.Good, 24, 0)}
		s.Internet.Address = netip.MustParseAddr(tt.addr)
		near := &fakeNear{city: tt.city}
		m, _, _ := newTestMonitors(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: s}, Near: near})
		body := do(h, "GET", "/admin/connection", nil).Body.String()
		if !strings.Contains(body, tt.want) {
			t.Errorf("%s in %q: no %s", tt.addr, tt.city, tt.want)
		}
		if (near.asked > 0) != tt.asks {
			t.Errorf("%s: asked for the city %d times", tt.addr, near.asked)
		}
	}
}

type fakeRouterName string

func (f fakeRouterName) Model(addr netip.Addr, _ string) string {
	if addr != netip.MustParseAddr("203.0.113.7") {
		return "asked about another one"
	}
	return string(f)
}

func TestNamesInTheBoxes(t *testing.T) {
	page := func(s connection.Status, model string) string {
		s.On, s.Router, s.Internet = true, box(connection.Good, 1, 0), box(connection.Good, 24, 0)
		m, _, _ := newTestMonitors(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: s}, Router: fakeRouterName(model)})
		body := do(h, "GET", "/admin/connection", nil).Body.String()
		_, path, _ := strings.Cut(body, `id="path"`)
		path, _, _ = strings.Cut(path, "</section>")
		return path
	}
	got := page(connection.Status{Link: ping.WiFi, WiFi: "<Home> 5G", Provider: 12400 * time.Microsecond}, "RT-1 <b>")
	for _, want := range []string{`<span title="WiFi">&lt;Home&gt; 5G</span>`, `<span>Model</span><b title="RT-1 &lt;b&gt;">RT-1 &lt;b&gt;</b>`, `>Your provider</span><b>12 ms</b>`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	got = page(connection.Status{Link: ping.WiFi}, "")
	if !strings.Contains(got, `<span title="WiFi">WiFi</span>`) || strings.Contains(got, "Model") || strings.Contains(got, ">Your provider</span>") {
		t.Errorf("nothing known: %s", got)
	}
}

func TestSpeedInTheRouterBox(t *testing.T) {
	page := func(speed connection.Speed) string {
		s := connection.Status{On: true, Router: box(connection.Good, 1, 0), Internet: box(connection.Good, 24, 0), Speed: speed}
		m, _, _ := newTestMonitors(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: s}})
		body := do(h, "GET", "/admin/connection", nil).Body.String()
		_, row, _ := strings.Cut(body, `id="router-speed"`)
		row, _, _ = strings.Cut(row, "</div>")
		return row
	}
	got := page(connection.Speed{Down: 86.4, Up: 4.24, Known: true})
	for _, want := range []string{`>Download</span><b data-mbit="86.4">86 Mbit/s</b>`, `>Upload</span><b data-mbit="4.24">4.2 Mbit/s</b>`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if got := page(connection.Speed{}); strings.Contains(got, "Download") {
		t.Errorf("a speed that isn't known: %s", got)
	}
}

func TestMbitText(t *testing.T) {
	for speed, want := range map[float64]string{
		0: "0 Mbit/s", 0.04: "0 Mbit/s", 0.05: "0.1 Mbit/s", 9.94: "9.9 Mbit/s", 9.96: "10 Mbit/s",
		940: "940 Mbit/s", 999.4: "999 Mbit/s", 999.6: "1.0 Gbit/s", 2350: "2.4 Gbit/s",
	} {
		if got := mbitText(speed); got != want {
			t.Errorf("%v: %q, want %q", speed, got, want)
		}
	}
}

type seenNetworks map[string]bool

func (s seenNetworks) Model(_ netip.Addr, network string) string { s[network] = true; return "" }

// The router is the same one during an outage and with a VPN, so it mustn't look
// like another network: then its name would be forgotten.
func TestRouterStaysTheSame(t *testing.T) {
	seen := seenNetworks{}
	ask := func(s connection.Status) {
		s.On, s.Router, s.Internet = true, box(connection.Good, 1, 0), box(connection.Good, 24, 0)
		m, _, _ := newTestMonitors(t)
		do(Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: &fakeConnection{status: s}, Router: seen}), "GET", "/admin/connection", nil)
	}
	for _, adapter := range []string{"Example Wi-Fi", "", "Example VPN"} {
		ask(connection.Status{Link: ping.WiFi, WiFi: "Home", Adapter: adapter, Tunnel: adapter == "Example VPN"})
	}
	if len(seen) != 1 {
		t.Errorf("%d networks, want 1: %v", len(seen), seen)
	}
	ask(connection.Status{Link: ping.WiFi, WiFi: "Cafe", Adapter: "Example Wi-Fi"})
	if len(seen) != 2 {
		t.Errorf("another WiFi looks like the same network: %v", seen)
	}
}

func TestSwitchTheTarget(t *testing.T) {
	for _, tt := range []struct{ addr, button, value, done string }{
		{"1.1.1.1", "Ping Google instead", "google", "google true"},
		{"8.8.8.8", "Ping Cloudflare instead", "cloudflare", "google false"},
	} {
		s := connection.Status{On: true, Router: box(connection.Good, 1, 0), Internet: box(connection.Good, 24, 0)}
		s.Internet.Address = netip.MustParseAddr(tt.addr)
		f := &fakeConnection{status: s}
		m, _, _ := newTestMonitors(t)
		h := Handler(NewStore(nil), Options{Monitors: m, Alerts: newTestControl(t, ""), Connection: f})
		body := do(h, "GET", "/admin/connection", nil).Body.String()
		if want := `name="to" value="` + tt.value + `" aria-label="` + tt.button + `"`; !strings.Contains(body, want) {
			t.Errorf("%s: no %s", tt.addr, want)
		}
		if r := do(h, "POST", "/admin/connection/target", url.Values{"to": {tt.value}}); r.Code != http.StatusSeeOther || !slices.Equal(f.done, []string{tt.done}) {
			t.Errorf("%s: %d, %v", tt.value, r.Code, f.done)
		}
		if r := do(h, "POST", "/admin/connection/target", url.Values{"to": {"203.0.113.7"}}); r.Code != http.StatusBadRequest || len(f.done) != 1 {
			t.Errorf("an address of someone else: %d, %v", r.Code, f.done)
		}
	}
}
