package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

var (
	iphlpapi     = windows.NewLazySystemDLL("iphlpapi.dll")
	getSettings  = iphlpapi.NewProc("GetInterfaceDnsSettings")
	setSettings  = iphlpapi.NewProc("SetInterfaceDnsSettings")
	freeSettings = iphlpapi.NewProc("FreeInterfaceDnsSettings")
)

// Why the DNS of an adapter can't be changed, besides ErrTunnel.
var (
	errDialed  = errors.New("a VPN or dial-up connection picks the DNS itself")
	errNetwork = errors.New("this WiFi network has its own DNS in the Windows settings. Change it there")
)

// Supported is false on a Windows 10 from before 2020, which can't do this.
func Supported() bool { return getSettings.Find() == nil && setSettings.Find() == nil }

// New is the switch for this computer. path keeps what was set by hand before,
// and lookUp measures one server.
func New(path string, lookUp func(ctx context.Context, server string) (time.Duration, error)) *Switch {
	return newSwitch(path, thisPC{}, lookUp)
}

// settings is DNS_INTERFACE_SETTINGS, version 1.
type settings struct {
	version                                                    uint32
	flags                                                      uint64
	domain, nameServer, searchList                             *uint16
	registrationEnabled, registerAdapterName, llmnr, queryName uint32
	profileNameServer                                          *uint16
}

const (
	forIPv6       = 1 // DNS_SETTING_IPV6
	hasNameServer = 2 // DNS_SETTING_NAMESERVER
)

type thisPC struct{}

func (thisPC) card() (card, error) {
	// Any address on the internet does, it's only for the way out.
	out := netip.AddrFrom4([4]byte{1, 1, 1, 1})
	route, err := ping.RouteTo(out)
	if err != nil {
		return card{}, noNetwork(err)
	}
	// Below a VPN, and below Net Fusion.
	_, index, err := ping.OwnAddress(out)
	if err != nil {
		return card{}, noNetwork(err)
	}
	row := windows.MibIfRow2{InterfaceIndex: index}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
		return card{}, fmt.Errorf("read the network adapter: %w", err)
	}
	c := card{id: row.InterfaceGuid.String(), name: windows.UTF16ToString(row.Alias[:])}
	four, own4, err := byHand(row.InterfaceGuid, 0)
	if err != nil {
		return card{}, err
	}
	six, own6, _ := byHand(row.InterfaceGuid, forIPv6) // Fails where IPv6 is off.
	c.set = slices.Concat(four, six)
	c.given, c.fixed = dhcp(c.id)
	switch {
	case route.Tunnel:
		c.locked = ErrTunnel
	case row.Type == windows.IF_TYPE_PPP:
		// The VPNs built into Windows look like dial-up.
		c.locked = errDialed
	case own4 || own6:
		// It wins over the adapter's, so changing that would do nothing here
		// and surprise someone on the next network.
		c.locked = errNetwork
	}
	c.ipv6 = len(six) > 0 || hasIPv6(int(index))
	return c, nil
}

func noNetwork(err error) error {
	if errors.Is(err, ping.ErrNoNetwork) {
		return errors.New("no internet connection, so there's no DNS to change")
	}
	return err
}

// byHand are the servers someone set on an adapter, none for automatic. network
// is true if they're only for the WiFi network it's on.
func byHand(id windows.GUID, flags uint64) (set []netip.Addr, network bool, err error) {
	s := settings{version: 1, flags: flags}
	// A GUID is bigger than a register, so Windows gets a pointer to a copy.
	code, _, _ := getSettings.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&s)))
	if code != 0 {
		return nil, false, fmt.Errorf("read the DNS setting: %w", windows.Errno(code))
	}
	defer func() { _, _, _ = freeSettings.Call(uintptr(unsafe.Pointer(&s))) }()
	// The settings of one WiFi network win over the adapter's.
	if own := parseList(windows.UTF16PtrToString(s.profileNameServer)); len(own) > 0 {
		return own, true, nil
	}
	return parseList(windows.UTF16PtrToString(s.nameServer)), false, nil
}

// dhcp is the DNS the router hands out. It's in the registry also while another
// one is set. fixed is true for an adapter that doesn't ask the router.
func dhcp(id string) (given []netip.Addr, fixed bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces\`+id, registry.QUERY_VALUE)
	if err != nil {
		return nil, false
	}
	defer k.Close()
	if on, _, err := k.GetIntegerValue("EnableDHCP"); err == nil && on == 0 {
		return nil, true
	}
	list, _, _ := k.GetStringValue("DhcpNameServer")
	return parseList(list), false
}

// parseList reads "1.1.1.1,1.0.0.1". Windows also separates them with spaces.
func parseList(s string) []netip.Addr {
	var out []netip.Addr
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if a, err := netip.ParseAddr(f); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// hasIPv6 is true with an address that reaches the internet.
func hasIPv6(index int) bool {
	in, err := net.InterfaceByIndex(index)
	if err != nil {
		return false
	}
	list, err := in.Addrs()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(list, func(a net.Addr) bool {
		p, err := netip.ParsePrefix(a.String())
		return err == nil && p.Addr().Is6() && !p.Addr().Is4In6() && p.Addr().IsGlobalUnicast() && !p.Addr().IsPrivate()
	})
}

func (thisPC) ask(id string, servers []netip.Addr) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return elevate.Run(exe, HelperFlag+" "+order(id, servers))
}

// RunHelper is the copy of CrayonKat with admin rights. It sets the DNS of one
// adapter and is done.
func RunHelper(arg string) error {
	id, servers, err := parseOrder(arg)
	if err != nil {
		return err
	}
	g, err := windows.GUIDFromString(id)
	if err != nil {
		return err
	}
	four := only4(servers)
	six := only6(servers)
	if err := setByHand(g, 0, four); err != nil {
		return err
	}
	if err := setByHand(g, forIPv6, six); err != nil && len(six) > 0 {
		return err
	}
	return nil
}

func setByHand(id windows.GUID, flags uint64, servers []netip.Addr) error {
	list, err := windows.UTF16PtrFromString(join(servers)) // Empty is automatic.
	if err != nil {
		return err
	}
	s := settings{version: 1, flags: flags | hasNameServer, nameServer: list}
	if code, _, _ := setSettings.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&s))); code != 0 {
		return fmt.Errorf("change the DNS: %w", windows.Errno(code))
	}
	return nil
}
