package probe

import (
	"errors"
	"syscall"
)

// Windows' "connection refused" code. The syscall package doesn't export it.
const wsaeconnrefused = syscall.Errno(10061)

// isRefused reports whether nothing was listening on the port.
func isRefused(err error) bool {
	return errors.Is(err, wsaeconnrefused)
}
