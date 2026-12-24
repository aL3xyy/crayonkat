//go:build !windows

package ping

import (
	"errors"
	"net/netip"
	"time"
)

// Pinger sends pings. Only Windows can so far.
type Pinger struct{}

// New always fails with errors.ErrUnsupported here.
func New() (*Pinger, error) { return nil, errors.ErrUnsupported }

// Close does nothing here.
func (*Pinger) Close() {}

// Ping always fails with errors.ErrUnsupported here.
func (*Pinger) Ping(netip.Addr, time.Duration) (Reply, error) {
	return Reply{}, errors.ErrUnsupported
}

// PingRouter always fails with errors.ErrUnsupported here.
func (*Pinger) PingRouter(netip.Addr, uint8, time.Duration) (Reply, error) {
	return Reply{}, errors.ErrUnsupported
}

// Moved counts nothing here.
func Moved(uint32) (in, out uint64, ok bool) { return 0, 0, false }

// RouteTo always fails with errors.ErrUnsupported here.
func RouteTo(netip.Addr) (Route, error) { return Route{}, errors.ErrUnsupported }
