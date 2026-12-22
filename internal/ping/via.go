package ping

import (
	"net/netip"
	"sync/atomic"
)

// way is one adapter of this machine.
type way struct {
	from  netip.Addr
	index uint32
}

var via atomic.Pointer[way]

// Via sends pings and the connections with Around to the internet over the
// adapter with this address and number. An address that isn't valid leaves the
// way to Windows again.
//
// Net Fusion needs it: everything to the internet goes into its adapter, and
// pings would be answered there, on this machine, in no time.
func Via(from netip.Addr, index uint32) {
	from = from.Unmap()
	if !from.Is4() {
		via.Store(nil)
		return
	}
	via.Store(&way{from, index})
}

// isHome is whether addr is on this machine or in the home network, which never
// goes through Net Fusion.
func isHome(addr netip.Addr) bool {
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast()
}

// intoFusion is whether Windows would send packets to addr into Net Fusion's
// adapter. The tests change it.
var intoFusion = leadsToFusion

// realWay is the adapter to use for addr instead of the one Windows picks. nil
// means Windows is right. That's also so for a VPN that only takes some
// addresses, like Tailscale: its routes come before Net Fusion's.
func realWay(addr netip.Addr) *way {
	w := via.Load()
	if w == nil || isHome(addr) || !intoFusion(addr) {
		return nil
	}
	return w
}

// fromFor is where a ping to addr leaves from, not valid if Windows picks.
func fromFor(addr netip.Addr) netip.Addr {
	w := realWay(addr)
	if w == nil {
		return netip.Addr{}
	}
	return w.from
}
