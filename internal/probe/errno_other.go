//go:build !windows

package probe

import "syscall"

// The OS error codes fromError looks for.
const (
	errRefused = syscall.ECONNREFUSED // Nothing listening on the port.
	errReset   = syscall.ECONNRESET   // The other side aborted the connection.
)
