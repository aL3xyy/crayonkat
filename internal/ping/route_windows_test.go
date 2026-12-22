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
	if _, err := RouteTo(netip.MustParseAddr("::1")); err == nil {
		t.Error("took an IPv6 address")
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
