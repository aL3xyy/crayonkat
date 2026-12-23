package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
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
	errDialed  = errors.New("a VPN or dial-up connection controls the DNS")
	errNetwork = errors.New("this WiFi network has its own DNS in the Windows settings. Change it there")
)

// Supported is false on a Windows 10 from before 2020, which can't do this.
func Supported() bool { return getSettings.Find() == nil && setSettings.Find() == nil }

// New is the switch for this computer. path keeps what was set by hand before,
// and lookUp measures one server.
func New(path string, lookUp func(ctx context.Context, server string) (time.Duration, error)) *Switch {
	s := newSwitch(path, thisPC{}, lookUp)
	if canHTTPS() {
		s.hows = append(s.hows, HTTPS)
	}
	if canTLS() {
		s.hows = append(s.hows, TLS)
	}
	return s
}

// settings is DNS_INTERFACE_SETTINGS3. Version 1 ends after profileNameServer.
type settings struct {
	version                                                    uint32
	flags                                                      uint64
	domain, nameServer, searchList                             *uint16
	registrationEnabled, registerAdapterName, llmnr, queryName uint32
	profileNameServer                                          *uint16
	_                                                          uint32
	_                                                          *uint16
	propertyCount                                              uint32
	properties                                                 *property
	_                                                          uint32
	_                                                          *property
}

const (
	forIPv6       = 1      // DNS_SETTING_IPV6
	hasNameServer = 2      // DNS_SETTING_NAMESERVER
	hasHTTPS      = 0x1000 // DNS_SETTING_DOH
)

type thisPC struct{}

func (thisPC) card() (card, error) {
	// Any address on the internet does, it's only for the way out.
	out := netip.AddrFrom4([4]byte{1, 1, 1, 1})
	route, err := ping.RouteTo(out)
	var index uint32
	if err == nil {
		// Below a VPN, and below Net Fusion.
		_, index, err = ping.OwnAddress(out)
	}
	only6 := false
	if errors.Is(err, ping.ErrNoNetwork) {
		if six, ok := ping.OnlyIPv6(); ok {
			index, only6, err = six, true, nil
		}
	}
	if err != nil {
		return card{}, noNetwork(err)
	}
	row := windows.MibIfRow2{InterfaceIndex: index}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil {
		return card{}, fmt.Errorf("read the network adapter: %w", err)
	}
	c := card{id: row.InterfaceGuid.String(), name: windows.UTF16ToString(row.Alias[:]), only6: only6}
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
	c.ipv6 = only6 || len(six) > 0 || hasIPv6(int(index))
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
func byHand(id windows.GUID, flags uint64) (set []server, network bool, err error) {
	s := settings{version: 1, flags: flags}
	if canHTTPS() {
		s.version = 3
	}
	// A GUID is bigger than a register, so Windows gets a pointer to a copy.
	code, _, _ := getSettings.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&s)))
	if code != 0 {
		return nil, false, fmt.Errorf("read the DNS setting: %w", windows.Errno(code))
	}
	defer func() { _, _, _ = freeSettings.Call(uintptr(unsafe.Pointer(&s))) }()
	// The settings of one WiFi network win over the adapter's.
	if own := parseList(windows.UTF16PtrToString(s.profileNameServer)); len(own) > 0 {
		return unsafely(own), true, nil
	}
	set = unsafely(parseList(windows.UTF16PtrToString(s.nameServer)))
	if s.version == 3 {
		readHTTPS(set, unsafe.Slice(s.properties, s.propertyCount))
	}
	readTLS(set)
	return set, false, nil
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

func (thisPC) listed(a netip.Addr) bool {
	_, ok := tlsEntry(a)
	return ok
}

func (thisPC) ask(id string, servers []server, drop []netip.Addr) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return elevate.Run(exe, HelperFlag+" "+order(id, servers, drop))
}

// RunHelper is the copy of CrayonKat with admin rights. It sets the DNS of one
// adapter, or only clears the cache, and is done.
func RunHelper(arg string) error {
	if arg == clearArg {
		return clearCache()
	}
	id, servers, drop, err := parseOrder(arg)
	if err != nil {
		return err
	}
	g, err := windows.GUIDFromString(id)
	if err != nil {
		return err
	}
	// First, so there's no moment in which they're asked in the open.
	if err := addTLS(servers); err != nil {
		return err
	}
	if err := setByHand(g, 0, only4(servers)); err != nil {
		return err
	}
	if err := setByHand(g, forIPv6, only6(servers)); err != nil && len(only6(servers)) > 0 {
		return err
	}
	// The old DNS gave the answers that are in there.
	return errors.Join(dropTLS(servers, drop), clearCache())
}

func setByHand(id windows.GUID, flags uint64, servers []server) error {
	addrs := make([]string, len(servers))
	for i, a := range servers {
		addrs[i] = a.addr.String()
	}
	list, err := windows.UTF16PtrFromString(strings.Join(addrs, ",")) // Empty is automatic.
	if err != nil {
		return err
	}
	s := settings{version: 1, flags: flags | hasNameServer, nameServer: list}
	if canHTTPS() {
		// Also without any, to turn off what was there.
		s.version, s.flags = 3, s.flags|hasHTTPS
		props, err := httpsProperties(servers)
		if err != nil {
			return err
		}
		if len(props) > 0 {
			s.propertyCount, s.properties = uint32(len(props)), &props[0]
		}
	}
	if code, _, _ := setSettings.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&s))); code != 0 {
		return fmt.Errorf("change the DNS: %w", windows.Errno(code))
	}
	return nil
}

// clearArg is the helper's argument for only clearing the cache.
const clearArg = "clear-cache"

func (thisPC) askClear() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return elevate.Run(exe, HelperFlag+" "+clearArg)
}

// clearCache is for the helper. The calls in Windows that do the same say it
// worked without admin rights too, and clear nothing.
func clearCache() error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// With its whole path, so no other ipconfig is started.
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "ipconfig.exe"), "/flushdns")
	cmd.SysProcAttr = &windows.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ipconfig: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

const testName = "example.com"

func (thisPC) remember() bool {
	done := make(chan bool, 1)
	go func() { done <- lookUp(testName, 0) }()
	select {
	case ok := <-done:
		return ok
	case <-time.After(2 * time.Second): // With a broken DNS it takes long.
		return false
	}
}

func (thisPC) remembers() bool { return lookUp(testName, onlyCached) }

const onlyCached = 0x10 // DNS_QUERY_NO_WIRE_QUERY

// lookUp asks Windows for a name, like every other program does.
func lookUp(name string, options uint32) bool {
	var list *windows.DNSRecord
	if err := windows.DnsQuery(name, windows.DNS_TYPE_A, options, nil, &list, nil); err != nil {
		return false
	}
	windows.DnsRecordListFree(list, 1) // DnsFreeRecordList
	return true
}
