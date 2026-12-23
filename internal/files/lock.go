package files

import (
	"errors"
	"os"
)

// ErrLocked means that another program holds the lock.
var ErrLocked = errors.New("in use by another program")

// Lock makes this the only program with path until release. It creates the file
// if it's missing and leaves it there: what counts is the lock, not the file.
// The system takes it away when the program ends, also after a crash.
func Lock(path string) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil // Closing lets go of the lock too.
}
