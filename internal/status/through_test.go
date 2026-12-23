package status

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/aL3xyy/crayonkat/internal/connection"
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
		line, _, _ := strings.Cut(after, "</div>")
		return line
	}
	google := []netip.Addr{netip.MustParseAddr("8.8.8.8")}
	if got := page(connection.Status{Tunnel: true, Adapter: "<b>Cloudflare", DNS: google}); !strings.Contains(got, `title="Cloudflare WARP"`) || !strings.Contains(got, "Google") {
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
	if got := page(connection.Status{Adapter: "Realtek", DNS: google}); strings.Contains(got, "VPN") || !strings.Contains(got, "Google") {
		t.Errorf("without a VPN: %s", got)
	}
	if got := page(connection.Status{}); got != ` data-live>` {
		t.Errorf("nothing known: %q", got)
	}
}
