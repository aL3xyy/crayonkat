package status

import (
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// through is what the internet box says about the way there: who
// answers the pings, which VPN the traffic takes, and who turns names into addresses. Empty parts aren't shown.
type through struct {
	Provider string // The ping to it.
	Ping     string
	Google   bool // It's Google, not Cloudflare.
	VPN      string
	DNS      string
}

// cloudflare is the address the city is asked at too.
var cloudflare = netip.AddrFrom4([4]byte{1, 1, 1, 1})

func (a *admin) toThrough(s connection.Status) through {
	to := dnsService(s.Internet.Address) // The pings go to two of them.
	if a.near != nil && s.Internet.Address == cloudflare {
		if city := a.near.City(network(s)); city != "" {
			to += ", " + city
		}
	}
	var provider string
	if s.Provider > 0 {
		provider = shortTime(s.Provider)
	}
	return through{Provider: provider, Ping: to, Google: to == "Google", VPN: vpnName(s.Adapter, s.Tunnel), DNS: dnsName(s.DNS, s.Router.Address, s.Tunnel)}
}

// changeRoute shows the picked game server after the internet, or leaves it out.
func (a *admin) changeRoute(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("on")
	if on != "0" && on != "1" {
		http.Error(w, "on=0 or on=1?", http.StatusBadRequest)
		return
	}
	if err := a.connection.SetOnRoute(on == "1"); err != nil {
		slog.Error("save if the game server is on the route", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
}

// pingOther changes who gets the pings for the internet box.
func (a *admin) pingOther(w http.ResponseWriter, r *http.Request) {
	to := r.PostFormValue("to")
	if to != "google" && to != "cloudflare" {
		http.Error(w, "It can only ping Cloudflare or Google.", http.StatusBadRequest)
		return
	}
	if err := a.connection.SetGoogle(to == "google"); err != nil {
		slog.Error("save ping setting", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
}

// vpns are found by a part of their adapter's name, in lower case. The first
// one that fits counts.
var vpns = []struct{ part, name string }{
	{"cloudflare", "Cloudflare WARP"},
	{"crayonkat warp", "Cloudflare WARP"}, // Our own tunnel to it.
	{"nordlynx", "NordVPN"},
	{"nordvpn", "NordVPN"},
	{"proton", "Proton VPN"},
	{"mullvad", "Mullvad VPN"},
	{"expressvpn", "ExpressVPN"},
	{"surfshark", "Surfshark"},
	{"windscribe", "Windscribe"},
	{"tailscale", "Tailscale"},
	{"zerotier", "ZeroTier"},
	{"openvpn", "OpenVPN"},
	{"wireguard", "WireGuard"},
	{"tap-windows", "On"}, // Many VPNs use this one.
}

// vpnName is the VPN behind an adapter's name, "" if it's none. One that isn't
// known goes by its adapter's name, but only when it's surely a tunnel: any
// network card has a name too.
func vpnName(adapter string, tunnel bool) string {
	lower := strings.ToLower(adapter)
	for _, v := range vpns {
		if strings.Contains(lower, v.part) {
			return v.name
		}
	}
	if !tunnel {
		return ""
	}
	return adapter // Empty while there's no network, though the tunnel stays.
}

// dnsServices are the public ones people set by hand, with their variants that
// block ads or malware.
var dnsServices = []struct {
	name  string
	addrs []netip.Prefix
}{
	// The last one is where the WARP app listens on this computer. It passes
	// the questions on to Cloudflare.
	{"Cloudflare", prefixes("1.1.1.0/29", "1.0.0.0/29", "2606:4700:4700::/48", "127.0.2.2/31")},
	{"Google", prefixes("8.8.8.8/32", "8.8.4.4/32", "2001:4860:4860::/48")},
	{"Quad9", prefixes("9.9.9.0/24", "149.112.112.0/24", "2620:fe::/48")},
	{"OpenDNS", prefixes("208.67.222.0/24", "208.67.220.0/24", "2620:119:35::/48", "2620:119:53::/48")},
	{"AdGuard", prefixes("94.140.14.0/24", "94.140.15.0/24", "2a10:50c0::/32")},
	{"NextDNS", prefixes("45.90.28.0/24", "45.90.30.0/24", "2a07:a8c0::/29")},
	{"Tailscale", prefixes("100.100.100.100/32")},
}

func prefixes(list ...string) []netip.Prefix {
	ps := make([]netip.Prefix, len(list))
	for i, s := range list {
		ps[i] = netip.MustParsePrefix(s)
	}
	return ps
}

// windowsDefaults are what Windows lists for IPv6 when nobody set a server.
// Nothing answers there.
var windowsDefaults = netip.MustParsePrefix("fec0:0:0:ffff::/64")

// dnsName says who answers at these DNS servers, "" if there are none. All of
// them count, in Windows' order: which one gets asked can change any time.
func dnsName(dns []netip.Addr, router netip.Addr, tunnel bool) string {
	var names []string
	unknown, home := "", false
	for _, addr := range dns {
		addr = addr.Unmap().WithZone("")
		if !addr.IsValid() || windowsDefaults.Contains(addr) {
			continue
		}
		name := dnsService(addr)
		if name == "" {
			name = dnsPlace(addr, router, tunnel)
			home = home || name != ""
		}
		switch {
		case name == "":
			if unknown == "" {
				unknown = addr.String()
			}
		case !slices.Contains(names, name):
			names = append(names, name)
		}
	}
	switch {
	case len(names) == 0:
		return unknown
	case unknown != "" && !home:
		// Next to a router it's most likely that router's public IPv6 address,
		// or the provider it asks anyway.
		names = append(names, "another")
	}
	for i := 1; i < len(names); i++ {
		names[i] = strings.Replace(names[i], "Your ", "your ", 1)
	}
	return strings.Join(names, " and ")
}

func dnsService(addr netip.Addr) string {
	for _, s := range dnsServices {
		if slices.ContainsFunc(s.addrs, func(p netip.Prefix) bool { return p.Contains(addr) }) {
			return s.name
		}
	}
	return ""
}

// dnsPlace is for a server without a known name, "" if it isn't near either.
// Which service a router asks can't be seen from here.
func dnsPlace(addr, router netip.Addr, tunnel bool) string {
	switch {
	case addr.IsLoopback():
		return "This computer"
	case addr == router, addr.IsLinkLocalUnicast():
		return "Your router"
	case addr.IsPrivate() && tunnel:
		return "Your VPN"
	case addr.IsPrivate():
		return "Home network"
	}
	return ""
}
