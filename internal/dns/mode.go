package dns

import (
	"errors"
	"net/netip"
	"slices"
)

// Mode is how the DNS is asked, for the page.
type Mode string

const (
	Off       Mode = "off" // The usual way.
	OnlyHTTPS Mode = "https"
	OnlyTLS   Mode = "tls"
)

var (
	ErrWarp   = errors.New("the Cloudflare WARP app controls the DNS while it's on. Turn it off in that app to change it here")
	errByHand = errors.New("you set this encrypted DNS in Windows yourself. Choose another one below to replace it")
	errNoMode = errors.New("no such mode")
)

// warpDNS is where the WARP app listens on this computer, if someone has it.
var warpDNS = []netip.Prefix{netip.MustParsePrefix("127.0.2.0/24"), netip.MustParsePrefix("fd01:db8:1111::/48")}

func isWarp(s server) bool {
	return slices.ContainsFunc(warpDNS, func(p netip.Prefix) bool { return p.Contains(s.addr.Unmap()) })
}

var encrypted = map[Mode]How{OnlyHTTPS: HTTPS, OnlyTLS: TLS}

// modes are the ones this Windows can do.
func (s *Switch) modes() []Mode {
	return slices.DeleteFunc([]Mode{Off, OnlyHTTPS, OnlyTLS}, func(m Mode) bool {
		h, ok := encrypted[m]
		return ok && !slices.Contains(s.hows, h)
	})
}

func mode(c card) Mode {
	// Without a server for one of IPv4 and IPv6, the router's is asked there, and
	// that one isn't encrypted.
	if len(only4(c.set)) == 0 || c.ipv6 && len(only6(c.set)) == 0 {
		return Off
	}
	h := howAll(c.set)
	for m, asks := range encrypted {
		if h == asks {
			return m
		}
	}
	return Off
}

// usesMine is true with a saved DNS, also if it was set before there was IPv6.
// Needs s.mu.
func (s *Switch) usesMine(c card) bool {
	return slices.ContainsFunc(s.mine, func(v saved) bool {
		return slices.Equal(c.set, unsafely(v.V4)) || slices.Equal(c.set, unsafely(slices.Concat(v.V4, v.V6)))
	})
}

// SetMode asks a service the encrypted way, or the usual way when that's turned
// off. It returns right away, and Status tells how it goes.
func (s *Switch) SetMode(m Mode) error {
	c, err := s.card()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return ErrBusy
	}
	if !slices.Contains(s.modes(), m) {
		return errNoMode
	}
	id := s.chosen(c)
	s.err, s.note = nil, ""
	switch {
	case m != Off && s.usesMine(c):
		return errNoSecure
	case m != Off:
		if id == Own {
			id = whose(c.set) // Only a part of it can be set.
		}
		if !s.isService(id) {
			id = services[0].id
		}
		return s.pick(c, id, encrypted[m])
	case s.isService(id):
		return s.pick(c, id, UDP)
	case mode(c) != Off:
		return errByHand
	}
	return nil
}
