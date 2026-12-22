// Package ping asks a machine for a sign of life with an ICMP echo, the same
// thing the ping command sends, and measures how long the answer takes.
package ping

import (
	"errors"
	"time"
)

// Reply is the answer to one ping.
type Reply struct {
	RTT time.Duration // There and back.
	// TTL starts at 64, 128 or 255 on the other side, and every router on the
	// way back takes one off. When it changes, the way back did too.
	TTL uint8
}

var (
	// ErrNoAnswer is a lost ping: it went out, and nothing came back in time.
	ErrNoAnswer = errors.New("no answer")
	// ErrNoNetwork means the ping never left, there's no network to send it on.
	ErrNoNetwork = errors.New("no network")
)
