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
	ErrWarp   = errors.New("the Cloudflare WARP app picks the DNS while it's on. Turn it off there to change it here")
	errByHand = errors.New("you set this encrypted DNS in Windows yourself. Pick another one below to leave it")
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
	id := chosen(c)
	s.err = nil
	switch {
	case m != Off:
		if id == Own {
			id = whose(c.set) // Only a part of it can be set.
		}
		if !isService(id) {
			id = services[0].id
		}
		return s.pick(c, id, encrypted[m])
	case isService(id):
		return s.pick(c, id, UDP)
	case mode(c) != Off:
		return errByHand
	}
	return nil
}
