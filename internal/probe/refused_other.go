//go:build !windows

package probe

import (
	"errors"
	"syscall"
)

// isRefused reports whether nothing was listening on the port.
func isRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
