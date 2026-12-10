package probe

import "syscall"

// Windows' own codes for the same errors. The syscall package doesn't export them.
const (
	errRefused = syscall.Errno(10061) // WSAECONNREFUSED
	errReset   = syscall.Errno(10054) // WSAECONNRESET
)
