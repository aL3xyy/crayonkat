package ping

import (
	"fmt"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dnsOf lists the DNS servers set on an adapter. It only reads settings,
// nothing is sent.
func dnsOf(adapter uint32) ([]netip.Addr, error) {
	const flags = windows.GAA_FLAG_SKIP_UNICAST | windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_FRIENDLY_NAME
	size := uint32(16 << 10)
	var list *windows.IpAdapterAddresses
	var buf []uint64 // Keeps the list aligned, and alive until it's read.
	for try := 0; ; try++ {
		buf = make([]uint64, size/8+1)
		list = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		size = uint32(len(buf) * 8)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, list, &size)
		if err == nil {
			break
		}
		// Too small, and size is now what it needs. An adapter can come up in
		// between, so it gets a few tries.
		if err != windows.ERROR_BUFFER_OVERFLOW || try == 3 {
			return nil, fmt.Errorf("read the DNS servers: %w", err)
		}
	}
	for ; list != nil; list = list.Next {
		if list.IfIndex != adapter && list.Ipv6IfIndex != adapter {
			continue
		}
		var addrs []netip.Addr
		for s := list.FirstDnsServerAddress; s != nil; s = s.Next {
			if addr, ok := netip.AddrFromSlice(s.Address.IP()); ok {
				addrs = append(addrs, addr.Unmap())
			}
		}
		return addrs, nil
	}
	return nil, nil
}
