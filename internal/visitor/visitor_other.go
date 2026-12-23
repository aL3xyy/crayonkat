//go:build !windows

package visitor

import "net/netip"

// Servers often run CrayonKat under an account of its own, and people come
// through an SSH tunnel, which is yet another one. So there's no check.
func isOther(_, _ netip.AddrPort) (bool, error) { return false, nil }
