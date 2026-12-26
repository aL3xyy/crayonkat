package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// The old program and the new one talk through these. The new one writes its
// version into the file named in readyEnv once it works. failedEnv tells the
// old one, when it's started again, which version didn't and why.
const (
	readyEnv  = "CRAYONKAT_UPDATE_READY"
	failedEnv = "CRAYONKAT_UPDATE_FAILED"
)

// Backup is where the copy of the history goes during an update. It stays there
// if it couldn't be put back.
func Backup(history string) string { return history + ".before-update" }

// startLimit is how long a new version gets to start.
const startLimit = 30 * time.Second

func newPath(exe string) string { return exe + ".new" }
func oldPath(exe string) string { return exe + ".old" }

// Started says what an update has to do with this start, if anything.
type Started struct {
	ready string // where to say that it works
	// Failed is the version that didn't start, and Why the reason.
	Failed, Why string
}

// HowStarted reads what the last version left for this one. Call it once, at
// the start: it also removes it, so programs started from here don't see it.
func HowStarted() Started {
	s := Started{ready: os.Getenv(readyEnv)}
	s.Failed, s.Why, _ = strings.Cut(os.Getenv(failedEnv), " ")
	_ = os.Unsetenv(readyEnv)
	_ = os.Unsetenv(failedEnv)
	return s
}

// Ready tells the old version that this one works, so it can go. Then it
// removes the old program, but only once the old version has agreed: until
// then that file is the only way back. Windows keeps it until the old one has
// ended, so this tries for a while, and again at the next start.
//
// The copy of the history goes too. It's only still there if the old version
// was cut off before it could remove it.
func (s Started) Ready(ctx context.Context, version, history string) error {
	if s.ready != "" {
		if err := files.Replace(s.ready, []byte(version)); err != nil {
			return fmt.Errorf("tell the old version that this one works: %w", err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if s.Failed != "" {
		return nil // Back after an update that failed. Better keep everything.
	}
	if s.ready == "" && underWay(history) {
		return nil // Started by hand. What's left over goes at a later start.
	}
	go func() {
		for range 150 {
			if s.agreed() {
				_ = remove(Backup(history))
				if err := os.Remove(oldPath(exe)); err == nil || errors.Is(err, fs.ErrNotExist) {
					return
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
	return nil
}

// underWay says if an update may still be going on. It makes the copy of the
// history first, and takes far less than 5 minutes.
func underWay(history string) bool {
	copied, err := os.Stat(Backup(history))
	return err == nil && time.Since(copied.ModTime()).Abs() < 5*time.Minute
}

// agreed says if the old version is done with this one. It takes its file away
// when it is. When it isn't, it ends this program first.
func (s Started) agreed() bool {
	if s.ready == "" {
		return true
	}
	_, err := os.Stat(s.ready)
	return errors.Is(err, fs.ErrNotExist)
}

// Staged is a downloaded and checked version that's ready to be swapped in.
type Staged struct {
	Version string
	exe     string
	wait    time.Duration
}

// Run swaps the programs, starts the new one with the same arguments and waits
// until it says that it works. If it doesn't, everything is put back and the
// old one is started again. Nobody should lose their monitoring because of an
// update.
//
// Call it when everything is closed, as the last thing before the program
// ends. history is the database file, and settings are the files that a new
// version may change too. An error means that nothing runs now.
func (s *Staged) Run(history string, settings ...string) error {
	old, why := s.swap(history, settings)
	if why == nil {
		return nil
	}
	if _, err := start(old, failedEnv+"="+s.Version+" "+why.Error()); err != nil {
		return fmt.Errorf("install %s: %w. Starting the old version again didn't work either: %w", s.Version, why, err)
	}
	return nil
}

// swap returns where the old program is, for when it failed. Normally that has
// its name back. If Windows didn't allow that, it still has the other one. It
// can't be told from the files: an .old can also be left from an update before.
func (s *Staged) swap(history string, settings []string) (old string, err error) {
	old = s.exe
	// What has been done so far, to be undone in reverse order.
	var undo []func() error
	defer func() {
		if err == nil {
			return
		}
		for i := len(undo) - 1; i >= 0; i-- {
			err = errors.Join(err, undo[i]())
		}
	}()

	// A new version may change the history so that the old one can't read it
	// anymore. The copy is made now, because one from before the stop could
	// miss the newest checks.
	backup := Backup(history)
	// If it can't be put back, it's the only history the old one can surely read.
	keep := false
	undo = append(undo, func() error { return remove(newPath(s.exe)) }, func() error {
		if keep {
			return nil
		}
		return remove(backup)
	})
	// SQLite removes this one when it closes the history. If it's still there,
	// the newest checks are in it, and a copy of the main file would miss them.
	if _, err := os.Stat(history + "-wal"); err == nil {
		return old, errors.New("the history is still in use")
	}
	if err := copyFile(history, backup); err != nil {
		return old, fmt.Errorf("copy the history: %w", err)
	}

	before := readAll(settings)

	// Windows doesn't let a running program be replaced, but it can be renamed.
	if err := remove(oldPath(s.exe)); err != nil {
		return old, err
	}
	if err := rename(s.exe, oldPath(s.exe)); err != nil {
		return old, err
	}
	old = oldPath(s.exe)
	undo = append(undo, func() error {
		err := rename(oldPath(s.exe), s.exe)
		if err == nil {
			old = s.exe
		}
		return err
	})
	if err := rename(newPath(s.exe), s.exe); err != nil {
		return old, err
	}
	// Renamed and not removed, so a new program that Windows still holds on to
	// doesn't block the way for the old one.
	undo = append(undo, func() error { return rename(s.exe, newPath(s.exe)) })

	ready := s.exe + ".ready"
	if err := remove(ready); err != nil {
		return old, err
	}
	defer remove(ready)
	p, err := start(s.exe, readyEnv+"="+ready)
	if err != nil {
		return old, err
	}
	if err := s.waitReady(p, ready); err != nil {
		undo = append(undo, func() error {
			if err := restore(history, backup); err != nil {
				keep = true
				return fmt.Errorf("put the history back: %w. The copy from before the update is still at %s", err, backup)
			}
			return nil
		}, func() error { return putBack(before) })
		return old, err
	}
	// It runs. From here on nothing may be undone, not even for a leftover.
	_ = remove(backup)
	return old, nil
}

// waitReady returns once the new version says that it works. If it ends or
// takes too long, it's stopped before this returns.
func (s *Staged) waitReady(p *os.Process, ready string) error {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = p.Wait()
	}()
	limit := time.After(s.wait)
	for {
		if got, err := os.ReadFile(ready); err == nil && string(got) == s.Version {
			return nil
		}
		select {
		case <-ended:
			return errors.New("it ended right after the start")
		case <-limit:
			_ = p.Kill()
			select {
			case <-ended:
			case <-time.After(5 * time.Second): // It can't be ended. Go back anyway.
			}
			return fmt.Errorf("it wasn't ready after %v", s.wait)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// start runs exe with the arguments of this program and one more variable.
//
// Not with os/exec: that gives the new program an output that leads nowhere,
// and CrayonKat would think someone reads its errors there instead of showing
// them in a box.
func start(exe, env string) (*os.Process, error) {
	args := append([]string{exe}, os.Args[1:]...)
	return os.StartProcess(exe, args, &os.ProcAttr{
		Env:   append(os.Environ(), env),
		Files: []*os.File{nil, nil, nil}, // None, but Windows wants all three named.
	})
}

// restore puts the copy of the history back. The files SQLite keeps next to it
// belong to the one that's replaced, and would damage the copy.
func restore(history, backup string) error {
	for _, side := range []string{"-wal", "-shm"} {
		if err := remove(history + side); err != nil {
			return err
		}
	}
	return rename(backup, history)
}

// readAll keeps the settings in memory. They're small, and some have secrets in
// them that shouldn't be left around in a second file. One that can't be read
// isn't a reason to stop: it only can't be put back.
func readAll(paths []string) map[string][]byte {
	all := make(map[string][]byte)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				slog.Warn("keep the settings for the update", "err", err)
			}
			continue
		}
		all[path] = data
	}
	return all
}

// putBack writes the settings that the new version changed.
func putBack(before map[string][]byte) error {
	var errs []error
	for path, data := range before {
		if now, err := os.ReadFile(path); err == nil && bytes.Equal(now, data) {
			continue
		}
		errs = append(errs, files.Replace(path, data)) // It waits for a blocked file by itself.
	}
	return errors.Join(errs...)
}

// remove is fine with a file that isn't there.
func remove(path string) error {
	return patiently(func() error {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

func rename(from, to string) error {
	return patiently(func() error { return os.Rename(from, to) })
}

// patiently tries do for 2 seconds. On Windows a program that just ended, or an
// antivirus looking at it, can hold on to a file for a moment.
func patiently(do func() error) error {
	var err error
	for range 20 {
		if err = do(); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close() // For the errors below.
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	return out.Close()
}
