// Package files writes the settings files.
package files

import (
	"os"
	"path/filepath"
	"time"
)

// Replace writes data to path so a crash can't leave half a file. It goes to
// a temporary file in the same folder, is flushed to disk, and then replaces
// the old file in one rename, which is atomic on the same disk: after a power
// cut there's either the old file or the new one. That matters on a Raspberry
// Pi, where pulling the plug is how it gets turned off.
//
// A new file can only be read by its owner. An existing one keeps its mode, so
// a save doesn't quietly change who can read it.
func Replace(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crayonkat-*.tmp")
	if err != nil {
		return err
	}
	// Removing after a successful rename fails harmlessly, the name is gone.
	defer os.Remove(tmp.Name())
	if info, err := os.Stat(path); err == nil {
		if err := tmp.Chmod(info.Mode().Perm()); err != nil {
			tmp.Close()
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	// Without Sync the rename can reach the disk before the data does, and a
	// power cut then leaves an empty file under the real name.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// rename tries for up to 2 seconds while another program blocks one of the
// files. On Windows an antivirus or a backup can do that, mostly for a few
// milliseconds. Callers can hold a lock meanwhile, so it doesn't wait longer.
func rename(from, to string) error {
	end := time.Now().Add(2 * time.Second)
	for wait := 5 * time.Millisecond; ; wait = min(2*wait, 100*time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil || !blocked(err) || time.Now().After(end) {
			return err
		}
		time.Sleep(wait)
	}
}

// syncDir flushes the folder itself, so the rename (a change to the folder)
// survives a power cut too, not just the file's data. Best effort: Windows
// can't sync a folder, and the file is already complete either way.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	defer d.Close()
	_ = d.Sync()
}
