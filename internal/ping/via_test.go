package ping

import (
	"net/netip"
	"testing"
)

func TestVia(t *testing.T) {
	defer Via(netip.Addr{}, 0)
	tailscale := netip.MustParseAddr("100.101.102.103")
	intoFusion = func(a netip.Addr) bool { return a != tailscale }
	defer func() { intoFusion = leadsToFusion }()
	here, out := netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("1.1.1.1")
	if fromFor(out).IsValid() {
		t.Error("an address before anyone set one")
	}
	Via(here, 1)
	if got := fromFor(out); got != here {
		t.Errorf("internet: from %v", got)
	}
	for _, home := range []string{"192.168.1.1", "10.0.0.1", "127.0.0.1", tailscale.String()} {
		if got := fromFor(netip.MustParseAddr(home)); got.IsValid() {
			t.Errorf("%s: from %v", home, got)
		}
	}
	Via(netip.Addr{}, 0)
	if fromFor(out).IsValid() {
		t.Error("still set after it ended")
	}
}
