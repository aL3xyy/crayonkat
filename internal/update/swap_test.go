package update

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

// The programs in these tests are copies of this test program with a word at
// the end of the file, which says how that "version" behaves. They're started
// for real: a swap that only works on paper would be worth nothing.
const marker = "\ncrayonkat-test:"

func TestMain(m *testing.M) {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		panic(err)
	}
	if i := bytes.LastIndex(data, []byte(marker)); i >= 0 && len(data)-i < 40 {
		actAs(string(data[i+len(marker):]), filepath.Dir(exe))
		return
	}
	os.Exit(m.Run())
}

// actAs is what the copies do instead of running tests.
func actAs(kind, dir string) {
	// Complete in one step, or the test could read a note that's still empty.
	note := func(name, text string) {
		if err := files.Replace(filepath.Join(dir, name), []byte(text)); err != nil {
			panic(err)
		}
	}
	s := HowStarted()
	switch kind {
	case "old":
		note("old-started", s.Failed+"|"+s.Why)
	case "good":
		note("app.json", "changed by the new one")
		note("app.db", "changed by the new one")
		if err := s.Ready(context.Background(), "v0.2.0", filepath.Join(dir, "app.db")); err != nil {
			panic(err)
		}
		time.Sleep(time.Second) // Long enough to see that nobody stops it.
		note("new-still-ran", "")
	case "wrong version":
		_ = s.Ready(context.Background(), "v0.1.9", filepath.Join(dir, "app.db"))
		time.Sleep(time.Minute)
	case "crashes":
		note("app.json", "changed by the new one")
		note("app.db", "changed by the new one")
		note("app.db-wal", "changed by the new one")
		os.Exit(3)
	case "holds the history":
		note("app.db", "changed by the new one")
		// A folder that isn't empty can't be removed, like a file that an
		// antivirus still has open.
		if err := os.MkdirAll(filepath.Join(dir, "app.db-wal", "x"), 0o700); err != nil {
			panic(err)
		}
		os.Exit(3)
	case "in the way":
		// Folders that aren't empty take both names, which no rename replaces.
		exe := filepath.Join(dir, "app.exe")
		if err := os.Rename(exe, exe+".moved"); err != nil {
			panic(err)
		}
		for _, path := range []string{exe, newPath(exe)} {
			if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
				panic(err)
			}
		}
	case "even older":
		note("even-older-started", "")
	case "hangs":
		note("app.db", "changed by the new one")
		time.Sleep(time.Minute)
	}
}

func program(t *testing.T, path, kind string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, marker+kind...), 0o755); err != nil {
		t.Fatal(err)
	}
}

func kindOf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return "missing"
	}
	_, kind, _ := strings.Cut(string(data[max(0, len(data)-60):]), marker)
	return kind
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func waitFor(t *testing.T, path string) string {
	t.Helper()
	for range 200 {
		if data, err := os.ReadFile(path); err == nil {
			return string(data)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s never came", filepath.Base(path))
	return ""
}

func TestSwap(t *testing.T) {
	tests := []struct {
		name string
		new  string
		// The history wasn't closed, so nothing may be touched.
		inUse bool
		why   string // empty when the new version stays
	}{
		{name: "works", new: "good"},
		{name: "crashes at the start", new: "crashes", why: "it ended right after the start"},
		{name: "never gets ready", new: "hangs", why: "it wasn't ready after 2s"},
		{name: "is another version", new: "wrong version", why: "it wasn't ready after 2s"},
		{name: "isn't a program", new: "", why: "app.exe"},
		{name: "history in use", new: "good", inUse: true, why: "the history is still in use"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			exe, db := filepath.Join(dir, "app.exe"), filepath.Join(dir, "app.db")
			program(t, exe, "old")
			if tt.new == "" {
				if err := os.WriteFile(newPath(exe), []byte("not a program"), 0o755); err != nil {
					t.Fatal(err)
				}
			} else {
				program(t, newPath(exe), tt.new)
			}
			if err := os.WriteFile(db, []byte("history"), 0o600); err != nil {
				t.Fatal(err)
			}
			settings, untouched := filepath.Join(dir, "app.json"), filepath.Join(dir, "same.json")
			for _, path := range []string{settings, untouched} {
				if err := os.WriteFile(path, []byte("settings"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(untouched)
			if err != nil {
				t.Fatal(err)
			}
			if tt.inUse {
				if err := os.WriteFile(db+"-wal", nil, 0o600); err != nil {
					t.Fatal(err)
				}
				// Left from the update before. It must not be what's started.
				program(t, oldPath(exe), "even older")
			}

			// Only now, so every program is written before the first one starts.
			// Linux refuses to start a file that's still open for writing, also
			// when it's a process started at that moment that has it open.
			t.Parallel()

			s := &Staged{Version: "v0.2.0", exe: exe, wait: 20 * time.Second} // CI can be slow.
			if strings.Contains(tt.why, "after 2s") {
				s.wait = 2 * time.Second
			}
			if err := s.Run(db, settings, untouched, filepath.Join(dir, "missing.json")); err != nil {
				t.Fatal(err)
			}

			wantKind, wantHistory, gone := "old", "history", []string{"app.exe.new", "app.exe.old", "app.exe.ready", "app.db.before-update"}
			if tt.why == "" {
				wantKind, wantHistory = "good", "changed by the new one"
				waitFor(t, filepath.Join(dir, "new-still-ran"))
			} else {
				got := waitFor(t, filepath.Join(dir, "old-started"))
				if !strings.HasPrefix(got, "v0.2.0|") || !strings.Contains(got, tt.why) {
					t.Errorf("the old version was told %q, want v0.2.0 and %q", got, tt.why)
				}
				if tt.inUse {
					gone = []string{"app.exe.new", "app.db.before-update", "even-older-started"}
				} else {
					gone = append(gone, "app.db-wal")
				}
			}
			if got := kindOf(t, exe); got != wantKind {
				t.Errorf("the program is %q, want %q", got, wantKind)
			}
			if got, err := os.ReadFile(db); err != nil || string(got) != wantHistory {
				t.Errorf("history = %q, %v, want %q", got, err, wantHistory)
			}
			wantSettings := "settings"
			if tt.why == "" {
				wantSettings = "changed by the new one"
			}
			if got, err := os.ReadFile(settings); err != nil || string(got) != wantSettings {
				t.Errorf("settings = %q, %v, want %q", got, err, wantSettings)
			}
			if after, err := os.Stat(untouched); err != nil || !os.SameFile(before, after) {
				t.Errorf("a file that didn't change was written again (%v)", err)
			}
			if exists(filepath.Join(dir, "missing.json")) {
				t.Error("made a settings file that wasn't there")
			}
			for _, name := range gone {
				// The new version cleans up in the background.
				path := filepath.Join(dir, name)
				for range 200 {
					if !exists(path) {
						break
					}
					time.Sleep(50 * time.Millisecond)
				}
				if exists(path) {
					t.Errorf("%s is left over", name)
				}
			}
			// Windows can't clean up the folder while a program in it runs.
			time.Sleep(300 * time.Millisecond)
		})
	}
}

// When the old program can't get its name back, it's started under the other
// one, so there's always something that runs.
func TestSwapNameTaken(t *testing.T) {
	dir := t.TempDir()
	exe, db := filepath.Join(dir, "app.exe"), filepath.Join(dir, "app.db")
	program(t, exe, "old")
	program(t, newPath(exe), "in the way")
	if err := os.WriteFile(db, []byte("history"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Staged{Version: "v0.2.0", exe: exe, wait: 20 * time.Second}
	if err := s.Run(db); err != nil {
		t.Fatal(err)
	}
	waitFor(t, filepath.Join(dir, "old-started"))
	if got := kindOf(t, oldPath(exe)); got != "old" {
		t.Errorf("the old program is %q", got)
	}
	time.Sleep(300 * time.Millisecond)
}

// When the copy of the history can't be put back, it's the only one that the
// old version can surely read. So it stays, and the reason says where it is.
func TestSwapKeepsCopy(t *testing.T) {
	dir := t.TempDir()
	exe, db := filepath.Join(dir, "app.exe"), filepath.Join(dir, "app.db")
	program(t, exe, "old")
	program(t, newPath(exe), "holds the history")
	if err := os.WriteFile(db, []byte("history"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Staged{Version: "v0.2.0", exe: exe, wait: 20 * time.Second}
	if err := s.Run(db); err != nil {
		t.Fatal(err)
	}
	backup := db + ".before-update"
	if got := waitFor(t, filepath.Join(dir, "old-started")); !strings.Contains(got, backup) {
		t.Errorf("the old version was told %q, want it to name %s", got, backup)
	}
	if got := kindOf(t, exe); got != "old" {
		t.Errorf("the program is %q, want the old one", got)
	}
	if got, err := os.ReadFile(backup); err != nil || string(got) != "history" {
		t.Errorf("the copy = %q, %v, want the history from before the update", got, err)
	}
	time.Sleep(300 * time.Millisecond)
}

// A copy that can't be made stops the update before anything is changed.
func TestSwapWithoutHistory(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app.exe")
	program(t, exe, "old")
	program(t, newPath(exe), "good")
	s := &Staged{Version: "v0.2.0", exe: exe, wait: time.Second}
	if err := s.Run(filepath.Join(dir, "missing.db")); err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, filepath.Join(dir, "old-started")); !strings.Contains(got, "copy the history") {
		t.Errorf("the old version was told %q", got)
	}
	if exists(newPath(exe)) {
		t.Error("the download is left over")
	}
	time.Sleep(300 * time.Millisecond)
}

// The PC can go off before the old version has cleaned up. The copy of the
// history is as big as the history, so the next start takes it away, unless
// that start is a way back: then it may still be needed.
//
// A copy that was just made can belong to an update that's still going on, when
// someone starts the new version by hand meanwhile.
func TestReadyRemovesOldCopy(t *testing.T) {
	for _, tt := range []struct {
		name, failed string
		age          time.Duration
		kept         bool
	}{
		{"left over", "", time.Hour, false},
		{"after an update that failed", "v0.2.0", time.Hour, true},
		{"during an update", "", time.Second, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "app.db")
			backup := db + ".before-update"
			for _, path := range []string{db, backup} {
				if err := os.WriteFile(path, []byte("history"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			made := time.Now().Add(-tt.age)
			if err := os.Chtimes(backup, made, made); err != nil {
				t.Fatal(err)
			}
			if err := (Started{Failed: tt.failed}).Ready(t.Context(), "v0.3.0", db); err != nil {
				t.Fatal(err)
			}
			for range 40 {
				if !exists(backup) {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if kept := exists(backup); kept != tt.kept {
				t.Errorf("the copy is still there: %v", kept)
			}
			if !exists(db) {
				t.Error("the history is gone")
			}
		})
	}
}
