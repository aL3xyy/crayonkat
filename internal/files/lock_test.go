package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	release, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Lock(path); !errors.Is(err, ErrLocked) {
		t.Errorf("the second one got %v, want ErrLocked", err)
		if err == nil {
			again()
		}
	}
	release()
	// The file stays, and that doesn't count as locked: a crash leaves it too.
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
	release, err = Lock(path)
	if err != nil {
		t.Fatalf("after the first one let go: %v", err)
	}
	release()

	// Something else is wrong, so nobody should be told to quit the other one.
	if _, err := Lock(filepath.Join(t.TempDir(), "missing", "x.lock")); err == nil || errors.Is(err, ErrLocked) {
		t.Errorf("without a folder = %v, want another error", err)
	}
}
