package ping

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getBestRoute = iphlpapi.NewProc("GetBestRoute")

// ipForwardRow is MIB_IPFORWARDROW.
type ipForwardRow struct {
	Dest, Mask, Policy uint32
	NextHop            uint32 // As it goes over the wire.
	IfIndex            uint32
	Type               uint32
	Proto, Age, NextAS uint32
	Metrics            [5]uint32
}

// routeIndirect is a route that goes through a router, MIB_IPROUTE_TYPE_INDIRECT.
const routeIndirect = 4

// RouteTo looks up how packets to addr leave this machine. Without a way to
// addr it's ErrNoNetwork.
func RouteTo(addr netip.Addr) (Route, error) {
	addr = addr.Unmap()
	if !addr.Is4() {
		return Route{}, fmt.Errorf("find the router to %v: not an IPv4 address", addr)
	}
	if err := getBestRoute.Find(); err != nil {
		return Route{}, fmt.Errorf("find the router: %w", err)
	}
	ip := addr.As4()
	var row ipForwardRow
	// It returns the error itself, not through GetLastError.
	code, _, _ := getBestRoute.Call(uintptr(binary.NativeEndian.Uint32(ip[:])), 0, uintptr(unsafe.Pointer(&row)))
	router, err := nextHop(windows.Errno(code), row)
	if err != nil {
		return Route{}, err
	}
	adapter := windows.MibIfRow2{InterfaceIndex: row.IfIndex}
	// Only for a label on the page, so not worth failing for.
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil {
		return Route{Router: router}, nil
	}
	r := Route{Router: router, Link: linkOf(adapter)}
	if s := adapter.ReceiveLinkSpeed; r.Link != "" && s != ^uint64(0) { // All ones: unknown.
		r.Speed = s
	}
	return r, nil
}

// linkOf only names real network cards. A VPN can call itself Ethernet too,
// with WiFi underneath.
func linkOf(adapter windows.MibIfRow2) Link {
	const hardware = 1 // The HardwareInterface bit.
	switch {
	case adapter.InterfaceAndOperStatusFlags&hardware == 0:
		return ""
	case adapter.Type == windows.IF_TYPE_IEEE80211:
		return WiFi
	case adapter.Type == windows.IF_TYPE_ETHERNET_CSMACD:
		return Cable
	}
	return ""
}

// nextHop reads the router from a route, or why there's no route.
func nextHop(code windows.Errno, row ipForwardRow) (netip.Addr, error) {
	switch code {
	case windows.ERROR_SUCCESS:
	case windows.ERROR_NETWORK_UNREACHABLE, windows.ERROR_HOST_UNREACHABLE, windows.ERROR_NOT_FOUND:
		return netip.Addr{}, fmt.Errorf("find the router: %w", ErrNoNetwork)
	default:
		return netip.Addr{}, fmt.Errorf("find the router: %w", code)
	}
	var hop [4]byte
	binary.NativeEndian.PutUint32(hop[:], row.NextHop)
	router := netip.AddrFrom4(hop)
	// On a direct route, the next hop is this machine or the other side.
	if row.Type != routeIndirect || router.IsUnspecified() {
		return netip.Addr{}, nil
	}
	return router, nil
}
