package ping

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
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

// FusionAdapter is the name of Net Fusion's adapter.
const FusionAdapter = "CrayonKat"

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
	if windows.UTF16ToString(adapter.Alias[:]) == FusionAdapter {
		// Not a VPN, and what it shows is about the real way out.
		r, below, err := beneathTunnel()
		if err != nil {
			return Route{}, err
		}
		r.Tunnel = false
		card := windows.MibIfRow2{InterfaceIndex: below}
		if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &card); err == nil {
			r.Adapter = windows.UTF16ToString(card.Description[:])
		}
		r.DNS, _ = dnsOf(below)
		return r, nil
	}
	// A tunnel, like the Cloudflare 1.1.1.1 app's. Its own packets still go out
	// through the router at home, the one to measure.
	r, below := routeOn(router, adapter), uint32(0)
	if isTunnel(adapter, router.IsValid()) {
		if r, below, err = beneathTunnel(); err != nil {
			return Route{}, err
		}
	}
	r.Adapter = windows.UTF16ToString(adapter.Description[:])
	// Also only for the page. A tunnel that sets no DNS leaves the one below.
	r.DNS, _ = dnsOf(row.IfIndex)
	if len(r.DNS) == 0 && below != 0 {
		r.DNS, _ = dnsOf(below)
	}
	return r, nil
}

// routeOn is the way out through router on adapter.
func routeOn(router netip.Addr, adapter windows.MibIfRow2) Route {
	r := Route{Router: router, Link: linkOf(adapter), Card: adapter.InterfaceIndex}
	if s := adapter.ReceiveLinkSpeed; r.Link != "" && s != ^uint64(0) { // All ones: unknown.
		r.Speed = s
	}
	if r.Link == WiFi {
		r.WiFi = networkName(adapter.InterfaceGuid)
	}
	return r
}

// beneathTunnel finds the router that a tunnel runs over. Without a way out it's
// ErrNoNetwork: the tunnel stays when the WiFi or cable under it is gone. A
// tunnel that blocks the home network is found by the watch, its pings to the
// router are refused. It also returns the adapter under the tunnel.
func beneathTunnel() (Route, uint32, error) {
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET, &table); err != nil {
		return Route{}, 0, fmt.Errorf("find the router under a tunnel: %w", err)
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	var routes []tableRoute
	adapters := map[uint32]windows.MibIfRow2{}
	for _, row := range table.Rows() {
		if row.NextHop.Family != windows.AF_INET {
			continue
		}
		adapter := windows.MibIfRow2{InterfaceIndex: row.InterfaceIndex}
		if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil {
			continue
		}
		// Windows adds the adapter's metric to the route's before it picks.
		ip := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceLuid: row.InterfaceLuid, InterfaceIndex: row.InterfaceIndex}
		if err := windows.GetIpInterfaceEntry(&ip); err != nil {
			continue
		}
		var ip4 [4]byte // Right after the family and port, as it goes over the wire.
		binary.NativeEndian.PutUint32(ip4[:], row.NextHop.Data[0])
		hop := netip.AddrFrom4(ip4)
		routes = append(routes, tableRoute{
			adapter: row.InterfaceIndex,
			router:  hop,
			metric:  row.Metric + ip.Metric,
			up:      adapter.OperStatus == windows.IfOperStatusUp,
			all:     row.DestinationPrefix.PrefixLength == 0,
			tunnel:  isTunnel(adapter, !hop.IsUnspecified()),
		})
		adapters[row.InterfaceIndex] = adapter
	}
	best, ok := beneath(routes)
	if !ok {
		return Route{}, 0, fmt.Errorf("find the router under a tunnel: %w", ErrNoNetwork)
	}
	r := routeOn(best.router, adapters[best.adapter])
	r.Tunnel = true
	return r, best.adapter, nil
}

// ifTypePropVirtual is IF_TYPE_PROP_VIRTUAL, which Wintun tunnels use, like
// Cloudflare's and WireGuard's. x/sys doesn't have it.
const ifTypePropVirtual = 53

// isTunnel tells a VPN's own adapter. Not dial-up or PPPoE, which have no
// router either but are the connection itself, and not this machine's own.
// hasRouter is whether the route through it names a router.
func isTunnel(adapter windows.MibIfRow2, hasRouter bool) bool {
	if isCard(adapter) {
		return false
	}
	switch adapter.Type {
	case ifTypePropVirtual, windows.IF_TYPE_TUNNEL:
		return true // Some name a router, but it only exists inside the tunnel.
	case windows.IF_TYPE_ETHERNET_CSMACD:
		// A TAP adapter. With a router it can be a Hyper-V switch too, which the
		// real network card sits on, and then that router is the one at home.
		return !hasRouter
	}
	return false
}

// isCard tells a real network card from a VPN or a tunnel.
func isCard(adapter windows.MibIfRow2) bool {
	const hardware = 1 // The HardwareInterface bit.
	return adapter.InterfaceAndOperStatusFlags&hardware != 0
}

// linkOf only names real network cards. A VPN can call itself Ethernet too,
// with WiFi underneath.
func linkOf(adapter windows.MibIfRow2) Link {
	switch {
	case !isCard(adapter):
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

// OnlyIPv6 returns the adapter that IPv6 leaves by, on a network without IPv4. A
// VPN that brings IPv4 with it counts as having it.
func OnlyIPv6() (index uint32, ok bool) {
	var row ipForwardRow
	ip := [4]byte{1, 1, 1, 1}
	code, _, _ := getBestRoute.Call(uintptr(binary.NativeEndian.Uint32(ip[:])), 0, uintptr(unsafe.Pointer(&row)))
	if _, err := nextHop(windows.Errno(code), row); !errors.Is(err, ErrNoNetwork) {
		return 0, false
	}
	index, err := WayOut6()
	return index, err == nil
}

// WayOut6 is the number of the adapter that IPv6 leaves by. Without IPv6 it's
// ErrNoNetwork. The same if it would leave by a tunnel: Windows has one of its own, Teredo, that's up without any network.
func WayOut6() (index uint32, err error) {
	// Any address on the internet does. Nothing is sent.
	out := windows.SockaddrInet6{Addr: netip.MustParseAddr("2606:4700:4700::1111").As16()}
	err = windows.GetBestInterfaceEx(&out, &index)
	switch {
	case errors.Is(err, windows.ERROR_NETWORK_UNREACHABLE), errors.Is(err, windows.ERROR_HOST_UNREACHABLE), errors.Is(err, windows.ERROR_NOT_FOUND):
		return 0, fmt.Errorf("find the way out over IPv6: %w", ErrNoNetwork)
	case err != nil:
		return 0, fmt.Errorf("find the way out over IPv6: %w", err)
	}
	adapter := windows.MibIfRow2{InterfaceIndex: index}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil {
		return 0, fmt.Errorf("find the way out over IPv6: %w", err)
	}
	if isTunnel(adapter, true) {
		return 0, fmt.Errorf("find the way out over IPv6: %w", ErrNoNetwork)
	}
	return index, nil
}

// OwnAddress is this machine's address on the adapter that packets to addr
// leave by, below a tunnel if there's one, and the adapter's number.
func OwnAddress(addr netip.Addr) (netip.Addr, uint32, error) {
	ip := addr.Unmap().As4()
	var row ipForwardRow
	code, _, _ := getBestRoute.Call(uintptr(binary.NativeEndian.Uint32(ip[:])), 0, uintptr(unsafe.Pointer(&row)))
	router, err := nextHop(windows.Errno(code), row)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	index := row.IfIndex
	adapter := windows.MibIfRow2{InterfaceIndex: index}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil {
		return netip.Addr{}, 0, fmt.Errorf("find the way out: %w", err)
	}
	if isTunnel(adapter, router.IsValid()) {
		if _, index, err = beneathTunnel(); err != nil {
			return netip.Addr{}, 0, err
		}
	}
	card, err := net.InterfaceByIndex(int(index))
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("find the way out: %w", err)
	}
	addrs, err := card.Addrs()
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("find the way out: %w", err)
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !p.Addr().IsLinkLocalUnicast() {
			return p.Addr(), index, nil
		}
	}
	return netip.Addr{}, 0, fmt.Errorf("find the way out: %w", ErrNoNetwork)
}
