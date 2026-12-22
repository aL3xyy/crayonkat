//go:build !windows

package ping

import (
	"net/netip"
	"syscall"
)

// Around does nothing here, because Net Fusion only works on Windows.
func Around(_, _ string, _ syscall.RawConn) error { return nil }

func leadsToFusion(netip.Addr) bool { return false }
