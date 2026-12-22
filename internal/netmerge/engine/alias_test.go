//go:build windows

package engine

import (
	"net"
	"testing"
)

// needLoopbackAliases skips when 127.0.0.2/3 can't be bound. Linux and Windows answer for all of
// 127/8; macOS needs `sudo ifconfig lo0 alias 127.0.0.2/32` (and .3) first.
func needLoopbackAliases(t testing.TB) {
	t.Helper()
	for _, ip := range []string{"127.0.0.2", "127.0.0.3"} {
		ln, err := net.Listen("tcp4", ip+":0")
		if err != nil {
			t.Skipf("%s is not bindable; on macOS run: sudo ifconfig lo0 alias %s/32", ip, ip)
		}
		ln.Close()
	}
}
