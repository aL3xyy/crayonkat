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
			err := w.check(t.Context(), 0)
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
	if err := w.check(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := w.check(t.Context(), 0); err == nil {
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
	if err := w.check(t.Context(), 0); err != nil {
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
	if err := w.check(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if err := w.SetOn(false); err != nil {
		t.Fatal(err)
	}
	if s := w.Status(); s.Found.Version != "" || !s.Checked.IsZero() {
		t.Errorf("turned off but still shows the notice or the last look: %+v", s)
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

// Check now looks right away and says what it found. Pressing it again and
// again asks GitHub at most once a minute.
func TestWatcherCheckNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gets atomic.Int32
		w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
			gets.Add(1)
			return serve(t, "release.json.sig")(ctx, name)
		})
		if s := w.Status(); !s.Checked.IsZero() || s.Found.Version != "" {
			t.Fatalf("before any look: %+v", s)
		}
		start := time.Now()
		if err := w.CheckNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		s := w.Status()
		if s.Found.Version != "v0.1.1" || !s.Checked.Equal(start) || s.Err != nil {
			t.Fatalf("after a look: %+v", s)
		}
		time.Sleep(30 * time.Second)
		if err := w.CheckNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := gets.Load() / 2; n != 1 {
			t.Fatalf("looks after pressing twice in a minute = %d, want 1", n)
		}
		time.Sleep(31 * time.Second)
		if err := w.CheckNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := gets.Load() / 2; n != 2 {
			t.Fatalf("looks a minute later = %d, want 2", n)
		}
	})
}

// Off only stops the look every 6 hours. Pressing Check now is asking.
func TestWatcherCheckNowWhileOff(t *testing.T) {
	w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", serve(t, "release.json.sig"))
	if err := w.SetOn(false); err != nil {
		t.Fatal(err)
	}
	if err := w.CheckNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := w.Status(); s.On || s.Found.Version != "v0.1.1" {
		t.Errorf("status = %+v, want off with v0.1.1 found", s)
	}
}

// The menu says when a look failed, and stops saying it once one works.
func TestWatcherStatusKeepsTheError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fail := true
		w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
			if fail {
				return nil, errors.New("no internet")
			}
			return serve(t, "release.json.sig")(ctx, name)
		})
		if err := w.CheckNow(t.Context()); err == nil {
			t.Fatal("want an error")
		}
		if s := w.Status(); s.Err == nil || s.Checked.IsZero() {
			t.Fatalf("after a failed look: %+v", s)
		}
		// Within the minute, the same answer comes back without a new look.
		if err := w.CheckNow(t.Context()); err == nil {
			t.Fatal("the error went away without a new look")
		}
		fail = false
		time.Sleep(time.Minute)
		if err := w.CheckNow(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s := w.Status(); s.Err != nil {
			t.Errorf("still shows the old error: %v", s.Err)
		}
	})
}

// A look cut short because CrayonKat is stopping or the page was closed isn't
// a failed look, and shouldn't show up as one.
func TestWatcherCanceledLookNotKept(t *testing.T) {
	w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
		return nil, ctx.Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.CheckNow(ctx)
	if s := w.Status(); !s.Checked.IsZero() || s.Err != nil {
		t.Errorf("a canceled look was kept: %+v", s)
	}
}

// The server gives up on an answer after 10 s, and a look at a slow GitHub
// can take a minute. Check now stops in time to say it couldn't, also when
// it waits behind a look that's stuck.
func TestWatcherCheckNowGivesUpInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
			<-ctx.Done() // GitHub never answers
			return nil, ctx.Err()
		})
		stuck, stop := context.WithCancel(context.Background())
		go w.look(stuck, stuck, false) // the look every 6 hours, hanging
		synctest.Wait()

		start := time.Now()
		if err := w.CheckNow(context.Background()); err == nil {
			t.Fatal("want an error")
		}
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("Check now took %v while another look hung, want at most 8s", took)
		}
		stop()
		synctest.Wait()

		// Its own look hanging: the menu says it couldn't check.
		start = time.Now()
		if err := w.CheckNow(context.Background()); err == nil {
			t.Fatal("want an error")
		}
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("Check now took %v, want at most 8s", took)
		}
		if s := w.Status(); s.Err == nil || s.Checked.IsZero() {
			t.Errorf("a look that ran out of time isn't shown as failed: %+v", s)
		}
	})
}

// A look that was already running when looking was turned off doesn't bring
// the notice back when it finishes.
func TestWatcherOffDuringLook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		w := newTestWatcher(t, filepath.Join(t.TempDir(), "updates.json"), "v0.1.0", func(ctx context.Context, name string) ([]byte, error) {
			<-release
			return serve(t, "release.json.sig")(ctx, name)
		})
		done := make(chan struct{})
		go func() { w.CheckNow(context.Background()); close(done) }()
		synctest.Wait()
		if err := w.SetOn(false); err != nil {
			t.Fatal(err)
		}
		close(release)
		<-done
		if s := w.Status(); s.Found.Version != "" || !s.Checked.IsZero() {
			t.Errorf("the look from before turning off came back: %+v", s)
		}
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

// The same after a restart: an old release that's still signed could have a
// hole that the newest one fixed.
func TestWatcherRemembersTheNewest(t *testing.T) {
	seen := func(t *testing.T, content string) (*Watcher, string) {
		path := filepath.Join(t.TempDir(), "updates.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return newTestWatcher(t, path, "v0.1.0", serve(t, "release.json.sig")), path // Offers v0.1.1.
	}
	t.Run("older than last time", func(t *testing.T) {
		w, _ := seen(t, `{"newest":"v0.2.0"}`)
		if err := w.check(t.Context(), 0); err == nil {
			t.Error("no error, so the menu says that it's up to date")
		}
		if got, ok := w.Found(); ok {
			t.Errorf("offers %s", got.Version)
		}
	})
	for name, content := range map[string]string{"the same as last time": `{"newest":"v0.1.1"}`, "newer": `{"newest":"v0.1.0"}`, "nonsense": `{"newest":"zzz"}`, "first time": `{}`} {
		t.Run(name, func(t *testing.T) {
			w, path := seen(t, content)
			if err := w.check(t.Context(), 0); err != nil {
				t.Fatal(err)
			}
			if got, _ := w.Found(); got.Version != "v0.1.1" {
				t.Errorf("found %q", got.Version)
			}
			// The switch must not forget it.
			if err := w.SetOn(false); err != nil {
				t.Fatal(err)
			}
			if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"newest":"v0.1.1"`) || !strings.Contains(string(data), `"off":true`) {
				t.Errorf("saved %s", data)
			}
		})
	}
	// Someone's typo in there may have been about the switch. Leave it to them.
	t.Run("damaged file", func(t *testing.T) {
		w, path := seen(t, `{"off":true`)
		if err := w.check(t.Context(), 0); err != nil {
			t.Fatal(err)
		}
		if data, _ := os.ReadFile(path); string(data) != `{"off":true` {
			t.Errorf("replaced it with %s", data)
		}
	})
}
