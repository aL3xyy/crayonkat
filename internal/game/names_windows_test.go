package game

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProgramNames(t *testing.T) {
	names, err := programNames()
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(names, filepath.Base(self)) {
		t.Errorf("%s isn't in the %d names", filepath.Base(self), len(names))
	}
}

func BenchmarkRunning(b *testing.B) {
	for b.Loop() {
		if _, err := Running(); err != nil {
			b.Fatal(err)
		}
	}
}
