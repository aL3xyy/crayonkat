package dns

import (
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Windows keeps HTTPS for each adapter. For TLS it only has a list for the whole
// PC, of servers that are always asked this way.

// canHTTPS is true from Windows 11 on.
func canHTTPS() bool { return windows.RtlGetVersion().BuildNumber >= 22000 }

// canTLS is true from Windows 11 24H2 on.
func canTLS() bool { return windows.RtlGetVersion().BuildNumber >= 26100 }

// property is DNS_SERVER_PROPERTY.
type property struct {
	version, index, kind uint32
	https                *httpsSettings
}

// httpsSettings is DNS_DOH_SERVER_SETTINGS.
type httpsSettings struct {
	template *uint16
	flags    uint64
}

const (
	isHTTPS       = 1 // DnsServerDohProperty
	httpsWinKnows = 1 // DNS_DOH_SERVER_SETTINGS_ENABLE_AUTO
	httpsOn       = 2 // DNS_DOH_SERVER_SETTINGS_ENABLE
	httpsSoft     = 4 // DNS_DOH_SERVER_SETTINGS_FALLBACK_TO_UDP
)

func httpsProperties(servers []server) ([]property, error) {
	var out []property
	for i, s := range servers {
		if s.how() != HTTPS {
			continue
		}
		h := &httpsSettings{flags: httpsWinKnows}
		if s.way != winKnows {
			t, err := windows.UTF16PtrFromString(s.way)
			if err != nil {
				return nil, err
			}
			h.template, h.flags = t, httpsOn
		}
		if s.soft {
			h.flags |= httpsSoft
		}
		out = append(out, property{version: 1, index: uint32(i), kind: isHTTPS, https: h})
	}
	return out, nil
}

// readHTTPS adds what Windows says about HTTPS to its servers.
func readHTTPS(set []server, props []property) {
	for _, p := range props {
		if p.kind != isHTTPS || p.https == nil || int(p.index) >= len(set) {
			continue
		}
		s := &set[p.index]
		switch {
		case p.https.flags&httpsOn != 0:
			s.way = windows.UTF16PtrToString(p.https.template)
		case p.https.flags&httpsWinKnows != 0:
			s.way = winKnows
		default:
			continue
		}
		s.soft = p.https.flags&httpsSoft != 0
	}
}

const (
	secureList = `SYSTEM\CurrentControlSet\Services\Dnscache\Parameters\DohWellKnownServers\`
	tlsAlways  = 4 // In DotFlags: Windows uses it without being told to. More than that allows UDP.
)

// tlsEntry is a server the way it's on the list for TLS.
func tlsEntry(a netip.Addr) (s server, ok bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, secureList+a.String(), registry.QUERY_VALUE)
	if err != nil {
		return server{}, false
	}
	defer k.Close()
	name, _, err := k.GetStringValue("DotHost")
	flags, _, _ := k.GetIntegerValue("DotFlags")
	if err != nil || flags&tlsAlways == 0 {
		return server{}, false
	}
	if port, _, err := k.GetIntegerValue("DotPort"); err == nil && port != 853 {
		name += ":" + strconv.FormatUint(port, 10)
	}
	return server{addr: a, way: "tls://" + name, soft: flags != tlsAlways}, true
}

// readTLS adds the list to servers that aren't asked over HTTPS.
func readTLS(set []server) {
	for i := range set {
		if s, ok := tlsEntry(set[i].addr); ok && set[i].way == "" {
			set[i] = s
		}
	}
}

func addTLS(servers []server) error {
	if !slices.ContainsFunc(servers, func(s server) bool { return s.how() == TLS }) {
		return nil
	}
	// Someone can have turned TLS off for the whole PC. Then Windows would ignore
	// the list and ask in the open.
	if err := netsh("add", "global", "dot=yes"); err != nil {
		return err
	}
	for _, s := range servers {
		if s.how() != TLS {
			continue
		}
		now, ok := tlsEntry(s.addr)
		if ok && same([]server{s}, []server{now}) {
			continue
		}
		if ok {
			if err := netsh("delete", "encryption", "server="+s.addr.String(), "protocol=dot"); err != nil {
				return err
			}
		}
		name, port := s.tlsHost()
		// Only with a way back to UDP if someone had it like that: whoever blocks
		// it could read along again.
		soft := map[bool]string{false: "no", true: "yes"}[s.soft]
		if err := netsh("add", "encryption", "server="+s.addr.String(), fmt.Sprintf("dothost=%s:%d", name, port), "autoupgrade=yes", "udpfallback="+soft); err != nil {
			return err
		}
	}
	return nil
}

// dropTLS takes servers off the list. One that's asked over UDP from now on has to
// go too, whoever put it there: the list would win.
func dropTLS(now []server, drop []netip.Addr) error {
	for _, s := range now {
		if s.how() == UDP {
			drop = append(drop, s.addr)
		}
	}
	var failed []error
	for _, a := range drop {
		if _, ok := tlsEntry(a); ok {
			failed = append(failed, netsh("delete", "encryption", "server="+a.String(), "protocol=dot"))
		}
	}
	return errors.Join(failed...)
}

// netsh is the only documented way to that list.
func netsh(args ...string) error {
	folder, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	c := exec.Command(filepath.Join(folder, "netsh.exe"), append([]string{"dns"}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("netsh dns %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
