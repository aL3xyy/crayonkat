package dns

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// How is the way Windows asks a DNS server.
type How string

const (
	UDP   How = "udp"   // The usual way, which anyone on the line can read.
	HTTPS How = "https" // Encrypted, and looks like any other website.
	TLS   How = "tls"   // Encrypted, on a port of its own.
)

// server is one DNS server and how to ask it. As text it's "1.1.1.1",
// "1.1.1.1=https://cloudflare-dns.com/dns-query", "1.1.1.1=tls://one.one.one.one"
// or "1.1.1.1=auto", if Windows knows the address for HTTPS itself. With ~ in
// place of = Windows may ask in the open when that fails.
type server struct {
	addr netip.Addr
	way  string // What's after the = or ~.
	soft bool
}

const winKnows = "auto"

func (s server) how() How {
	switch {
	case s.way == "":
		return UDP
	case strings.HasPrefix(s.way, "tls://"):
		return TLS
	}
	return HTTPS
}

func (s server) String() string {
	switch {
	case s.way == "":
		return s.addr.String()
	case s.soft:
		return s.addr.String() + "~" + s.way
	}
	return s.addr.String() + "=" + s.way
}

// MarshalText is for the saved file, which had plain addresses at first.
func (s server) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText reads what String writes.
func (s *server) UnmarshalText(text []byte) (err error) {
	*s, err = parseServer(string(text))
	return err
}

var (
	host = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	// A path, and what a template may have in braces.
	path = regexp.MustCompile(`^/[A-Za-z0-9/._~{}?=&%+:-]*$`)
)

// parseServer is strict, because the helper with admin rights uses it.
func parseServer(text string) (server, error) {
	bad := fmt.Errorf("not a DNS server: %q", text)
	i := strings.IndexAny(text, "=~")
	addr, way, soft := text, "", false
	if i >= 0 {
		addr, way, soft = text[:i], text[i+1:], text[i] == '~'
	}
	a, err := netip.ParseAddr(addr)
	if err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() || len(text) > 300 {
		return server{}, bad
	}
	switch {
	case i < 0 || way == winKnows:
	case strings.HasPrefix(way, "https://"):
		at, rest, ok := strings.Cut(strings.TrimPrefix(way, "https://"), "/")
		if !ok || !path.MatchString("/"+rest) || !goodHost(at) {
			return server{}, bad
		}
	case way == "tls://": // Windows takes one without a name, then it checks none.
	case strings.HasPrefix(way, "tls://"):
		if !goodHost(strings.TrimPrefix(way, "tls://")) {
			return server{}, bad
		}
	default:
		return server{}, bad
	}
	return server{addr: a, way: way, soft: soft}, nil
}

// goodHost is true for a name or an [IPv6 address], with or without a port.
func goodHost(s string) bool {
	if in, rest, ok := strings.Cut(strings.TrimPrefix(s, "["), "]"); ok && s[0] == '[' {
		a, err := netip.ParseAddr(in)
		if err != nil || !a.Is6() || a.Zone() != "" {
			return false
		}
		s = "v6" + rest
	}
	name, port, ok := strings.Cut(s, ":")
	if n, err := strconv.ParseUint(port, 10, 16); ok && (err != nil || n == 0) {
		return false
	}
	return host.MatchString(name)
}

func parseServers(list string) ([]server, error) {
	if list == "" {
		return nil, nil
	}
	parts := strings.Split(list, ",")
	if len(parts) > 8 {
		return nil, errors.New("too many DNS servers")
	}
	out := make([]server, len(parts))
	for i, p := range parts {
		var err error
		if out[i], err = parseServer(p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func join(servers []server) string {
	list := make([]string, len(servers))
	for i, s := range servers {
		list[i] = s.String()
	}
	return strings.Join(list, ",")
}

// tlsHost is the name in the certificate of a TLS server, and its port.
func (s server) tlsHost() (name string, port uint16) {
	u, err := url.Parse(s.way)
	if err != nil {
		return "", 0
	}
	if n, err := strconv.ParseUint(u.Port(), 10, 16); err == nil {
		return u.Hostname(), uint16(n)
	}
	return u.Hostname(), 853
}

func unsafely(list []netip.Addr) []server { return with(list, "") }

func with(list []netip.Addr, way string) []server {
	out := make([]server, len(list))
	for i, a := range list {
		out[i] = server{addr: a, way: way}
	}
	return out
}

func only4(list []server) []server {
	return slices.DeleteFunc(slices.Clone(list), func(s server) bool { return !s.addr.Is4() })
}

func only6(list []server) []server {
	return slices.DeleteFunc(slices.Clone(list), func(s server) bool { return s.addr.Is4() })
}

func addrsOf(list []server) []netip.Addr {
	out := make([]netip.Addr, len(list))
	for i, s := range list {
		out[i] = s.addr
	}
	return out
}

// howAll is how all of them are asked, "" if they differ or Windows may ask in
// the open anyway.
func howAll(list []server) How {
	if len(list) == 0 {
		return ""
	}
	h := list[0].how()
	if slices.ContainsFunc(list, func(s server) bool { return s.how() != h || s.soft }) {
		return ""
	}
	return h
}
