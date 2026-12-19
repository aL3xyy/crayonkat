package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// newTestWatcher trusts the test key and gets the files from get instead of
// GitHub.
func newTestWatcher(t *testing.T, path, current string, get func(ctx context.Context, name string) ([]byte, error)) *Watcher {
	t.Helper()
	w := NewWatcher(current, path)
	w.trusted = []string{string(read(t, "test.pub"))}
	w.get = get
	return w
}

// serve hands out the files in testdata, with sig as the signature.
func serve(t *testing.T, sig string) func(context.Context, string) ([]byte, error) {
	return func(_ context.Context, name string) ([]byte, error) {
		if name == "release.json.sig" {
			name = sig
		}
		return read(t, name), nil
	}
}

func TestWatcherCheck(t *testing.T) {
	tests := []struct {
		name    string
		current string
		sig     string
		want    string // the version found, or nothing
		wantErr bool
	}{
		{name: "newer", current: "v0.1.0", sig: "release.json.sig", want: "v0.1.1"},
		{name: "already up to date", current: "v0.1.1", sig: "release.json.sig"},
		// A fake notice could send people to a fake download.
		{name: "bad signature", current: "v0.1.0", sig: "release.json.stranger.sig", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), tt.current, serve(t, tt.sig))
			err := w.check(t.Context())
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error: %v", err, tt.wantErr)
			}
			got, ok := w.Found()
			if ok != (tt.want != "") || got.Version != tt.want {
				t.Fatalf("found %+v %v, want %q", got, ok, tt.want)
			}
			if ok && got.URL != "https://github.com/aL3xyy/crayonkat/releases/tag/v0.1.1" {
				t.Errorf("url = %q", got.URL)
			}
		})
	}
}

// A failed look later on, like no internet, doesn't hide what was found.
func TestWatcherKeepsWhatItFound(t *testing.T) {
	fail := false
	w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
		if fail {
			return nil, errors.New("no internet")
		}
		return serve(t, "release.json.sig")(ctx, name)
	})
	if err := w.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := w.check(t.Context()); err == nil {
		t.Fatal("want an error")
	}
	if _, ok := w.Found(); !ok {
		t.Error("the notice went away")
	}
}

// An older list that's still signed, like one GitHub served from a cache,
// doesn't move the notice back to a lower version.
func TestWatcherNeverGoesBack(t *testing.T) {
	w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", serve(t, "release.json.sig"))
	w.found = Release{Version: "v0.2.0", URL: repo + "/releases/tag/v0.2.0"}
	if err := w.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.Found(); got.Version != "v0.2.0" {
		t.Errorf("found %s after an older list, want v0.2.0", got.Version)
	}
}

// The switch is a small extra. A broken file shouldn't stop the monitoring.
func TestWatcherBrokenSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "updates.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := NewWatcher("v0.1.0", path); !w.On() {
		t.Error("a broken file should mean on, the default")
	}
}

func TestWatcherSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "updates.json")
	w := newTestWatcher(t, path, "v0.1.0", serve(t, "release.json.sig"))
	if !w.On() {
		t.Fatal("should be on until someone turns it off")
	}
	if err := w.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := w.SetOn(false); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Found(); ok {
		t.Error("turned off but still shows the notice")
	}
	// The choice is still there after a restart.
	if again := newTestWatcher(t, path, "v0.1.0", nil); again.On() {
		t.Error("on again after a restart")
	}
}

func TestWatcherRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gets atomic.Int32
		w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
			gets.Add(1)
			return serve(t, "release.json.sig")(ctx, name)
		})
		looks := func() int32 { synctest.Wait(); return gets.Load() / 2 } // two files per look
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { w.Run(ctx); close(done) }()

		if n := looks(); n != 1 {
			t.Fatalf("looks at the start = %d, want 1", n)
		}
		time.Sleep(5 * time.Hour)
		if n := looks(); n != 1 {
			t.Fatalf("looks after 5h = %d, want 1", n)
		}
		time.Sleep(2 * time.Hour) // 7h
		if n := looks(); n != 2 {
			t.Fatalf("looks after 7h = %d, want 2", n)
		}
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(72 * time.Hour)
		if n := looks(); n != 2 {
			t.Fatalf("looked while off: %d", n)
		}
		// Turning it on looks right away, not up to 6 hours later.
		if err := w.SetOn(true); err != nil {
			t.Fatal(err)
		}
		if n := looks(); n != 3 {
			t.Fatalf("looks after turning on = %d, want 3", n)
		}
		cancel()
		<-done
	})
}

func TestGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Write([]byte("hello"))
		case "/huge":
			w.Write([]byte(strings.Repeat("x", maxFileSize+1)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	get := httpGet(srv.Client(), srv.URL+"/")

	if b, err := get(t.Context(), "ok"); err != nil || string(b) != "hello" {
		t.Errorf("ok = %q, %v", b, err)
	}
	// No release yet, or GitHub has a bad day.
	if _, err := get(t.Context(), "missing"); err == nil {
		t.Error("404 gave no error")
	}
	// The list is tiny. Something big is wrong and shouldn't fill the memory.
	if _, err := get(t.Context(), "huge"); err == nil {
		t.Error("a huge file gave no error")
	}
}
