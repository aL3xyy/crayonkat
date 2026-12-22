package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackground(t *testing.T) {
	path := filepath.Join(t.TempDir(), "background.json")
	b := newBackground(path)
	if !b.On() {
		t.Error("off without a file")
	}
	if !b.firstTime() || b.firstTime() {
		t.Error("the message should show exactly once")
	}
	changes := 0
	b.onChange(func() {
		changes++
		b.On() // The window asks right away, so nothing may be locked.
	})
	if err := b.SetOn(false); err != nil || b.On() || changes != 1 {
		t.Errorf("turned off: on %v, %d changes, %v", b.On(), changes, err)
	}
	b = newBackground(path)
	if b.On() || b.firstTime() {
		t.Error("forgotten after a restart")
	}
	if err := b.SetOn(true); err != nil || !newBackground(path).On() {
		t.Errorf("not on again: %v", err)
	}
}

func TestBackgroundBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "background.json")
	if err := os.WriteFile(path, []byte(`{"off":tr`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !newBackground(path).On() {
		t.Error("off with a broken file")
	}
}

// A change that can't be saved isn't made: it would be gone after a restart.
func TestBackgroundCantSave(t *testing.T) {
	b := newBackground(filepath.Join(t.TempDir(), "missing", "background.json"))
	b.onChange(func() { t.Error("changed anyway") })
	if err := b.SetOn(false); err == nil || !b.On() {
		t.Errorf("on %v, %v", b.On(), err)
	}
}
