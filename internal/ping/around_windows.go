package ping

import (
	"math/bits"
	"net/netip"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Around is for net.Dialer.Control. It makes a connection to the internet leave
// by the adapter given to Via.
//
// Net Fusion's adapter accepts every connection right here and only then asks
// the real server. A check would take that for an answer, and a dead server
// would be up.
func Around(_, address string, conn syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil
	}
	way := realWay(to.Addr().Unmap())
	if way == nil {
		return nil
	}
	const unicastIf = 31 // IP_UNICAST_IF and IPV6_UNICAST_IF.
	// IPv4 wants the number the way it goes over the wire, IPv6 doesn't.
	level, index := syscall.IPPROTO_IP, int(int32(bits.ReverseBytes32(way.index)))
	if !to.Addr().Unmap().Is4() {
		// Not always the same adapter: at home there may only be IPv4, and IPv6
		// comes from the phone.
		six, err := wayOut6()
		if err != nil {
			return err
		}
		level, index = syscall.IPPROTO_IPV6, int(six)
	}
	var set error
	if err := conn.Control(func(fd uintptr) {
		set = syscall.SetsockoptInt(syscall.Handle(fd), level, unicastIf, index)
	}); err != nil {
		return err
	}
	return set
}

// leadsToFusion asks Windows for the adapter it would use for addr.
func leadsToFusion(addr netip.Addr) bool {
	var to windows.Sockaddr = &windows.SockaddrInet6{Addr: addr.As16()}
	if addr.Is4() {
		to = &windows.SockaddrInet4{Addr: addr.As4()}
	}
	var adapter windows.MibIfRow2
	if err := windows.GetBestInterfaceEx(to, &adapter.InterfaceIndex); err != nil {
		return false // No way there at all, so the connection fails by itself.
	}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil {
		return false
	}
	return windows.UTF16ToString(adapter.Alias[:]) == FusionAdapter
}

// wayOut6 is the adapter IPv6 leaves by without Net Fusion. Without one it's
// the error that Windows gives then.
func wayOut6() (uint32, error) {
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET6, &table); err != nil {
		return 0, err
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	best, lowest := uint32(0), ^uint32(0)
	for _, row := range table.Rows() {
		if row.DestinationPrefix.PrefixLength != 0 {
			continue
		}
		adapter := windows.MibIfRow2{InterfaceIndex: row.InterfaceIndex}
		if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &adapter); err != nil || adapter.OperStatus != windows.IfOperStatusUp || isTunnel(adapter, true) {
			continue
		}
		ip := windows.MibIpInterfaceRow{Family: windows.AF_INET6, InterfaceLuid: row.InterfaceLuid, InterfaceIndex: row.InterfaceIndex}
		if err := windows.GetIpInterfaceEntry(&ip); err != nil {
			continue
		}
		if m := row.Metric + ip.Metric; m < lowest {
			best, lowest = row.InterfaceIndex, m
		}
	}
	if best == 0 {
		return 0, windows.WSAENETUNREACH
	}
	return best, nil
}
