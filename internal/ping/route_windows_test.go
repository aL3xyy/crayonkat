package ping

import (
	"errors"
	"net/netip"
	"testing"

	"golang.org/x/sys/windows"
)

func TestRouteTo(t *testing.T) {
	// This machine itself is reached without a router.
	if got, err := RouteTo(netip.MustParseAddr("127.0.0.1")); err != nil || got.Router.IsValid() {
		t.Errorf("to this machine: %v, %v", got, err)
	}
	// Whatever network the test runs on, it has none or a real one.
	got, err := RouteTo(netip.MustParseAddr("1.1.1.1"))
	if err != nil && !errors.Is(err, ErrNoNetwork) {
		t.Error(err)
	}
	t.Logf("to 1.1.1.1: %+v, %v", got, err)
	if got.Link != "" {
		if in, _, ok := Moved(got.Card); !ok || in == 0 {
			t.Errorf("adapter %d moved %d bytes, %v", got.Card, in, ok)
		}
	}
	if _, _, ok := Moved(0); ok {
		t.Error("counted without an adapter")
	}
	if _, err := RouteTo(netip.MustParseAddr("::1")); err == nil {
		t.Error("took an IPv6 address")
	}
}

// The answer depends on the network the test runs on, but it's one of these.
func TestWayOut6(t *testing.T) {
	index, err := WayOut6()
	if err != nil && !errors.Is(err, ErrNoNetwork) || err == nil && index == 0 {
		t.Errorf("WayOut6 = %d, %v", index, err)
	}
	t.Logf("%d, %v", index, err)
	if err != nil {
		return
	}
	adapter := windows.MibIfRow2{InterfaceIndex: index}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil || isTunnel(adapter, true) {
		t.Errorf("%s is a tunnel (%v)", windows.UTF16ToString(adapter.Alias[:]), err)
	}
}

// With any IPv4 at all, also a VPN's, it isn't one.
func TestOnlyIPv6(t *testing.T) {
	index, ok := OnlyIPv6()
	_, err := RouteTo(netip.MustParseAddr("1.1.1.1"))
	if ok && (err == nil || index == 0) {
		t.Errorf("adapter %d with IPv4: %v", index, err)
	}
}

func TestNextHop(t *testing.T) {
	const home = 0x0101A8C0 // 192.168.1.1 in a uint32 on x86 and ARM.
	tests := []struct {
		name string
		code windows.Errno
		row  ipForwardRow
		want string
		err  error
	}{
		{name: "router", row: ipForwardRow{NextHop: home, Type: routeIndirect}, want: "192.168.1.1"},
		{name: "same network", row: ipForwardRow{NextHop: home, Type: 3}},
		{name: "VPN without a router", row: ipForwardRow{Type: routeIndirect}},
		{name: "no way there", code: windows.ERROR_NETWORK_UNREACHABLE, err: ErrNoNetwork},
		{name: "wrong argument", code: windows.ERROR_INVALID_PARAMETER, err: windows.ERROR_INVALID_PARAMETER},
	}
	for _, tt := range tests {
		got, err := nextHop(tt.code, tt.row)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
		}
		want := netip.Addr{}
		if tt.want != "" {
			want = netip.MustParseAddr(tt.want)
		}
		if got != want {
			t.Errorf("%s: %v, want %v", tt.name, got, want)
		}
	}
}

func TestLinkOf(t *testing.T) {
	tests := []struct {
		name  string
		kind  uint32
		flags uint8
		want  Link
	}{
		{"WiFi card", windows.IF_TYPE_IEEE80211, 1, WiFi},
		{"network card", windows.IF_TYPE_ETHERNET_CSMACD, 1 | 4, Cable},
		{"VPN that looks like a network card", windows.IF_TYPE_ETHERNET_CSMACD, 4, ""},
		{"something else", windows.IF_TYPE_PPP, 1, ""},
	}
	for _, tt := range tests {
		if got := linkOf(windows.MibIfRow2{Type: tt.kind, InterfaceAndOperStatusFlags: tt.flags}); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestBeneathTunnel(t *testing.T) {
	// Whatever network the test runs on, a router found is a real address.
	r, _, err := beneathTunnel()
	if err != nil && !errors.Is(err, ErrNoNetwork) {
		t.Error(err)
	}
	if err == nil && (!r.Router.IsValid() || r.Router.IsUnspecified() || !r.Tunnel) {
		t.Errorf("found %+v", r)
	}
	t.Logf("beneath a tunnel: %+v, %v", r, err)
}

func TestIsTunnel(t *testing.T) {
	tests := []struct {
		name      string
		kind      uint32
		flags     uint8
		hasRouter bool
		want      bool
	}{
		{"WireGuard's", ifTypePropVirtual, 0, false, true},
		{"Cloudflare's, with a router of its own", ifTypePropVirtual, 0, true, true},
		{"tunnel", windows.IF_TYPE_TUNNEL, 0, false, true},
		{"tunnel with a router of its own", windows.IF_TYPE_TUNNEL, 0, true, true},
		{"TAP adapter", windows.IF_TYPE_ETHERNET_CSMACD, 4, false, true},
		// It looks like a TAP adapter, but its router is the one at home.
		{"Hyper-V switch", windows.IF_TYPE_ETHERNET_CSMACD, 0, true, false},
		{"network card", windows.IF_TYPE_ETHERNET_CSMACD, 1, true, false},
		{"network card without a router", windows.IF_TYPE_ETHERNET_CSMACD, 1, false, false},
		{"PPPoE or dial-up", windows.IF_TYPE_PPP, 0, false, false},
		{"this machine", windows.IF_TYPE_SOFTWARE_LOOPBACK, 0, false, false},
	}
	for _, tt := range tests {
		if got := isTunnel(windows.MibIfRow2{Type: tt.kind, InterfaceAndOperStatusFlags: tt.flags}, tt.hasRouter); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestDNSOf(t *testing.T) {
	// Whatever is set on this machine, they're real addresses.
	r, err := RouteTo(netip.MustParseAddr("1.1.1.1"))
	if err != nil {
		t.Skip("no network")
	}
	for _, addr := range r.DNS {
		if !addr.IsValid() || addr.IsUnspecified() {
			t.Errorf("DNS servers %v", r.DNS)
		}
	}
	t.Logf("through %q, DNS %v", r.Adapter, r.DNS)
	if got, err := dnsOf(1 << 30); err != nil || got != nil {
		t.Errorf("an adapter that isn't there: %v, %v", got, err)
	}
}

func BenchmarkRouteTo(b *testing.B) {
	for b.Loop() {
		_, _ = RouteTo(netip.MustParseAddr("1.1.1.1"))
	}
}
