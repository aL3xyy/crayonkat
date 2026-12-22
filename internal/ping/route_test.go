package ping

import (
	"net/netip"
	"testing"
)

func TestBeneath(t *testing.T) {
	home := netip.MustParseAddr("192.168.1.1")
	phone := netip.MustParseAddr("192.168.43.1")
	tests := []struct {
		name   string
		routes []tableRoute
		want   netip.Addr // Not valid: there's none.
		noHop  bool       // There's a way out, but without a router.
	}{
		{
			// The Cloudflare 1.1.1.1 app: its tunnel has no router and the
			// lowest metric, the WiFi's route stays underneath.
			name: "tunnel over WiFi",
			routes: []tableRoute{
				{adapter: 30, metric: 1, up: true, all: true, tunnel: true},
				{adapter: 12, router: home, metric: 35, up: true, all: true},
			},
			want: home,
		},
		{
			// The Cloudflare app 2026.6 on a real PC: many smaller routes instead
			// of one for every address, through a router that only exists inside
			// the tunnel and never answers.
			name: "tunnel with a router of its own",
			routes: []tableRoute{
				{adapter: 47, router: netip.MustParseAddr("192.0.2.1"), metric: 261, up: true, tunnel: true},
				{adapter: 6, router: home, metric: 25, up: true, all: true},
			},
			want: home,
		},
		{
			name: "tunnel with a router of its own, for every address",
			routes: []tableRoute{
				{adapter: 47, router: netip.MustParseAddr("192.0.2.1"), metric: 5, up: true, all: true, tunnel: true},
				{adapter: 6, router: home, metric: 25, up: true, all: true},
			},
			want: home,
		},
		{
			name:   "only a tunnel with a router of its own",
			routes: []tableRoute{{adapter: 47, router: netip.MustParseAddr("192.0.2.1"), metric: 5, up: true, all: true, tunnel: true}},
		},
		{
			// A network card on a Hyper-V switch: the switch's adapter isn't a
			// card, but it's how the packets leave.
			name: "tunnel over a virtual switch",
			routes: []tableRoute{
				{adapter: 30, metric: 1, up: true, all: true, tunnel: true},
				{adapter: 9, router: home, metric: 15, up: true, all: true},
				{adapter: 12, router: phone, metric: 50, up: true, all: true},
			},
			want: home,
		},
		{
			name: "cable and WiFi, the lower metric wins",
			routes: []tableRoute{
				{adapter: 12, router: phone, metric: 50, up: true, all: true},
				{adapter: 7, router: home, metric: 25, up: true, all: true},
			},
			want: home,
		},
		{
			name: "same metric, the first one",
			routes: []tableRoute{
				{adapter: 12, router: home, metric: 25, up: true, all: true},
				{adapter: 7, router: phone, metric: 25, up: true, all: true},
			},
			want: home,
		},
		{
			name:   "only the tunnel",
			routes: []tableRoute{{adapter: 30, metric: 1, up: true, all: true, tunnel: true}},
		},
		{
			name:   "unplugged card",
			routes: []tableRoute{{adapter: 30, metric: 1, up: true, all: true, tunnel: true}, {adapter: 12, router: home, metric: 25, all: true}},
		},
		{
			// Dialed by this computer. It's the connection itself, so there's no
			// router to measure, but there is a network.
			name: "tunnel over PPPoE",
			routes: []tableRoute{
				{adapter: 47, router: netip.MustParseAddr("192.0.2.1"), metric: 261, up: true, tunnel: true},
				{adapter: 20, router: netip.IPv4Unspecified(), metric: 30, up: true, all: true},
				{adapter: 6, router: netip.IPv4Unspecified(), metric: 281, up: true},
			},
			noHop: true,
		},
		{
			name: "PPPoE before a router with a higher metric",
			routes: []tableRoute{
				{adapter: 20, router: netip.IPv4Unspecified(), metric: 30, up: true, all: true},
				{adapter: 12, router: home, metric: 50, up: true, all: true},
			},
			noHop: true,
		},
		{
			name:   "only the way to the own network",
			routes: []tableRoute{{adapter: 6, router: netip.IPv4Unspecified(), metric: 281, up: true}},
		},
		{
			// Like a VPN that took the route for everything away.
			name: "only a route to the VPN's server",
			routes: []tableRoute{
				{adapter: 30, metric: 1, up: true, all: true, tunnel: true},
				{adapter: 12, router: home, metric: 300, up: true},
			},
			want: home,
		},
		{
			name: "the route for everything comes first",
			routes: []tableRoute{
				{adapter: 7, router: phone, metric: 5, up: true},
				{adapter: 12, router: home, metric: 300, up: true, all: true},
			},
			want: home,
		},
		{name: "nothing"},
	}
	for _, tt := range tests {
		got, ok := beneath(tt.routes)
		if ok != (tt.want.IsValid() || tt.noHop) || got.router != tt.want {
			t.Errorf("%s: %v, %v, want %v", tt.name, got.router, ok, tt.want)
		}
	}
}
