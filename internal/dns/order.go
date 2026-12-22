package dns

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// An order is what the helper gets: the adapter and its new servers, like
// "{4F21…}/1.1.1.1,1.0.0.1". No servers means automatic.
func order(card string, servers []netip.Addr) string {
	return card + "/" + join(servers)
}

func join(servers []netip.Addr) string {
	list := make([]string, len(servers))
	for i, a := range servers {
		list[i] = a.String()
	}
	return strings.Join(list, ",")
}

var guid = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}\}$`)

// parseOrder is strict: the helper has admin rights, and any program can try to
// start it with whatever it likes.
func parseOrder(s string) (card string, servers []netip.Addr, err error) {
	card, list, ok := strings.Cut(s, "/")
	if !ok || !guid.MatchString(card) {
		return "", nil, errors.New("this is only for CrayonKat itself")
	}
	if list == "" {
		return card, nil, nil
	}
	parts := strings.Split(list, ",")
	if len(parts) > 8 {
		return "", nil, errors.New("too many DNS servers")
	}
	for _, p := range parts {
		a, err := netip.ParseAddr(p)
		if err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() {
			return "", nil, fmt.Errorf("not a DNS server: %q", p)
		}
		servers = append(servers, a)
	}
	return card, servers, nil
}
