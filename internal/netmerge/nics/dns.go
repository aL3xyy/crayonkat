//go:build windows

package nics

import (
	"net/netip"
	"strings"
	"sync"
	"time"
)

// dnsCache keeps what the OS said about every adapter's DNS servers for a while: probes ask often,
// and on macOS and Linux each answer costs running a command.
var dnsCache struct {
	sync.Mutex
	at time.Time
	m  map[int][]netip.Addr
}

// DNSServers are the DNS servers the OS uses for the adapter with this index: the ones its router,
// ISP or phone handed out, or the ones set by hand. Link-local IPv6 servers are left out (they need a
// zone to be dialed). Nil if the OS does not say.
func DNSServers(index int) []netip.Addr {
	dnsCache.Lock()
	defer dnsCache.Unlock()
	if dnsCache.m == nil || time.Since(dnsCache.at) > 30*time.Second {
		dnsCache.m, _ = dnsServers() // a failure counts as "the OS does not say" until the next read
		if dnsCache.m == nil {
			dnsCache.m = map[int][]netip.Addr{}
		}
		dnsCache.at = time.Now()
	}
	return dnsCache.m[index]
}

// addDNS adds a server read from the OS if it can be dialed and is not there yet.
func addDNS(m map[int][]netip.Addr, index int, s string) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return
	}
	a = a.Unmap()
	// fec0:0:0:ffff::1-3 are Windows' placeholders for "no IPv6 DNS server".
	if a.IsUnspecified() || a.IsLinkLocalUnicast() || a.Zone() != "" || netip.MustParsePrefix("fec0::/10").Contains(a) {
		return
	}
	for _, b := range m[index] {
		if b == a {
			return
		}
	}
	m[index] = append(m[index], a)
}
