package dns

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

// An order is what the helper gets: the adapter and its new servers, like
// "{4F21…}/1.1.1.1,1.0.0.1". No servers means automatic. After a ; come the ones
// to take off the list for TLS.
func order(card string, servers []server, drop []netip.Addr) string {
	s := card + "/" + join(servers)
	if len(drop) > 0 {
		s += ";" + join(unsafely(drop))
	}
	return s
}

var guid = regexp.MustCompile(`^\{[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}\}$`)

// parseOrder is strict: the helper has admin rights, and any program can try to
// start it with whatever it likes.
func parseOrder(s string) (card string, servers []server, drop []netip.Addr, err error) {
	card, list, ok := strings.Cut(s, "/")
	if !ok || !guid.MatchString(card) {
		return "", nil, nil, errors.New("this is only for CrayonKat itself")
	}
	list, rest, ok := strings.Cut(list, ";")
	if servers, err = parseServers(list); err != nil || !ok {
		return card, servers, nil, err
	}
	others, err := parseServers(rest)
	if err != nil || len(others) == 0 || howAll(others) != UDP {
		return "", nil, nil, errors.New("not a list of addresses")
	}
	return card, servers, addrsOf(others), nil
}
