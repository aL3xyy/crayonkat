package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// background is whether CrayonKat keeps running when its window is closed,
// with an icon next to the clock. It's on until someone turns it off: closed
// by accident, no site would be checked and no alert sent.
type background struct {
	path string

	mu      sync.Mutex
	saved   backgroundFile
	changed func() // The window adds or takes off the icon.
}

type backgroundFile struct {
	Off bool `json:"off,omitzero"`
	// Told is true once the message about it was shown.
	Told bool `json:"told,omitzero"`
}

// newBackground reads the setting saved at path. A missing or broken file
// means on.
func newBackground(path string) *background {
	b := &background{path: path, changed: func() {}}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &b.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		b.saved = backgroundFile{}
		slog.Warn("background setting unreadable, leaving it on", "file", path, "err", err)
	}
	return b
}

// On says if closing the window leaves CrayonKat running.
func (b *background) On() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.saved.Off
}

// SetOn changes that and saves it.
func (b *background) SetOn(on bool) error {
	b.mu.Lock()
	next := b.saved
	next.Off = !on
	err := b.save(next)
	changed := b.changed
	b.mu.Unlock()
	if err == nil {
		changed()
	}
	return err
}

// onChange sets what runs after every change, on the goroutine that made it.
func (b *background) onChange(fn func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changed = fn
}

// firstTime is true once, for the message that it's still running. If that
// can't be saved, the message shows again after the next start.
func (b *background) firstTime() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.saved.Told {
		return false
	}
	next := b.saved
	next.Told = true
	if err := b.save(next); err != nil {
		slog.Warn("save background setting", "err", err)
		b.saved = next
	}
	return true
}

// save keeps next, unless it can't be written. Needs b.mu.
func (b *background) save(next backgroundFile) error {
	data, err := json.Marshal(next)
	if err == nil {
		err = files.Replace(b.path, data)
	}
	if err != nil {
		return fmt.Errorf("save background setting: %w", err)
	}
	b.saved = next
	return nil
}
