// Package ping asks a machine for a sign of life with an ICMP echo, the same
// thing the ping command sends, and measures how long the answer takes.
package ping

import (
	"errors"
	"net/netip"
	"time"
)

// Reply is the answer to one ping.
type Reply struct {
	From netip.Addr
	RTT  time.Duration // There and back.
	// TTL starts at 64, 128 or 255 on the other side, and every router on the
	// way back takes one off. When it changes, the way back did too.
	TTL uint8
}

// Route is how packets leave this machine.
type Route struct {
	// Router is where they go first. It isn't valid if there's none, like
	// with some VPNs.
	Router netip.Addr
	// Tunnel: the traffic goes through a tunnel, like the Cloudflare 1.1.1.1
	// app's, and Router is the one it runs over.
	Tunnel bool
	Link   Link
	Speed  uint64 // Of the cable or WiFi, in bits per second. 0 if it isn't known.
	WiFi   string // The name of the WiFi, "" with a cable or if it isn't known.
	// Card is the number of the WiFi or cable adapter, also under a tunnel. 0
	// if it isn't known.
	Card uint32
	// Adapter is what Windows calls the adapter the packets leave by, the
	// tunnel's if there's one. "" if it isn't known.
	Adapter string
	DNS     []netip.Addr // The DNS servers set there.
}

// Link is what connects this machine to its network, "" if it's neither of
// these, like a VPN.
type Link string

const (
	WiFi  Link = "wifi"
	Cable Link = "cable"
)

var (
	// ErrNoAnswer is a lost ping: it went out, and nothing came back in time.
	ErrNoAnswer = errors.New("no answer")
	// ErrNoNetwork means the ping never left, there's no network to send it on.
	ErrNoNetwork = errors.New("no network")
)
