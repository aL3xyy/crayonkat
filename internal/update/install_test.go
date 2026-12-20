package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstaller(t *testing.T) {
	good := []byte("the new program")
	sum := sha256.Sum256(good)
	file := File{Name: "crayonkat-windows-amd64.exe", Size: int64(len(good)), SHA256: hex.EncodeToString(sum[:])}
	tests := []struct {
		name   string
		body   string
		status int
		wrong  bool // ErrWrongFile
		fails  bool
	}{
		{name: "right", body: string(good)},
		{name: "changed", body: "the bad program", fails: true, wrong: true},
		{name: "too long", body: string(good) + "and more", fails: true, wrong: true},
		{name: "cut off", body: "the new", fails: true, wrong: true},
		{name: "not there", status: http.StatusNotFound, fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v0.2.0/"+file.Name {
					t.Errorf("asked for %s", r.URL.Path)
				}
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			in, stopped := newTestInstaller(t, srv.URL, Release{Version: "v0.2.0", File: file})
			if err := in.Start(); err != nil {
				t.Fatal(err)
			}
			p := waitInstall(t, in)
			saved, err := os.ReadFile(newPath(in.exe))
			if tt.fails {
				if p.State != Failed || errors.Is(p.Err, ErrWrongFile) != tt.wrong || in.Staged() != nil {
					t.Errorf("progress = %+v, staged %v", p, in.Staged())
				}
				if err == nil {
					t.Error("the bad download is still there")
				}
				return
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("the program wasn't told to stop")
			}
			if p.State != Restarting || p.Percent != 100 || string(saved) != string(good) {
				t.Errorf("progress = %+v, saved %q", p, saved)
			}
			if s := in.Staged(); s == nil || s.Version != "v0.2.0" || s.exe != in.exe || s.wait != startLimit {
				t.Errorf("staged = %+v", s)
			}
		})
	}
}

// Closing CrayonKat during the download closes it, and doesn't update it.
func TestInstallerClosed(t *testing.T) {
	asked, hold := make(chan struct{}, 2), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked <- struct{}{}
		<-hold
	}))
	defer srv.Close()
	defer close(hold)
	in, stopped := newTestInstaller(t, srv.URL, Release{Version: "v0.2.0", File: File{Name: "x", Size: 5}})
	ctx, closeWindow := context.WithCancel(t.Context())
	in.ctx = ctx
	for range 2 { // The second click changes nothing.
		if err := in.Start(); err != nil {
			t.Fatal(err)
		}
	}
	<-asked
	closeWindow()
	waitInstall(t, in)
	if in.Staged() != nil || len(stopped) != 0 || len(asked) != 0 {
		t.Errorf("staged %v, stopped %d, asked again %d", in.Staged(), len(stopped), len(asked))
	}
}

// Closed right when the download is done: still closed, not opened again.
func TestInstallerClosedAtTheEnd(t *testing.T) {
	in, _ := newTestInstaller(t, "", Release{})
	in.staged = &Staged{Version: "v0.2.0"}
	ctx, stop := context.WithCancelCause(t.Context())
	in.ctx = ctx
	if in.Staged() != nil {
		t.Error("staged while it still runs")
	}
	stop(nil) // What closing the window does.
	stop(errRestart)
	if in.Staged() != nil {
		t.Error("the window was closed first, but it would open again")
	}
}

func TestInstallerNothingToInstall(t *testing.T) {
	for _, r := range []Release{{}, {Version: "v0.2.0"}} { // The second has no file for this system.
		in, _ := newTestInstaller(t, "http://127.0.0.1:1", r)
		if err := in.Start(); err == nil {
			t.Errorf("%+v: no error", r)
		}
	}
}

func TestInstallerAfterGoingBack(t *testing.T) {
	w := NewWatcher("v0.1.0", filepath.Join(t.TempDir(), "updates.json"))
	in, err := NewInstaller(t.Context(), w, Started{Failed: "v0.2.0", Why: "it ended"}, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	if p := in.Progress(); p.State != Failed || p.Version != "v0.2.0" || !errors.Is(p.Err, ErrWentBack) {
		t.Errorf("progress = %+v", p)
	}
}

func newTestInstaller(t *testing.T, base string, r Release) (*Installer, chan struct{}) {
	t.Helper()
	stopped := make(chan struct{}, 1)
	ctx, cancel := context.WithCancelCause(t.Context())
	return &Installer{
		ctx:    ctx,
		found:  func() (Release, bool) { return r, r.Version != "" },
		stop:   func(why error) { cancel(why); stopped <- struct{}{} },
		exe:    filepath.Join(t.TempDir(), "app.exe"),
		base:   base + "/",
		client: http.DefaultClient,
	}, stopped
}

func waitInstall(t *testing.T, in *Installer) Progress {
	t.Helper()
	for range 200 {
		if p := in.Progress(); p.State != Downloading {
			return p
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("still downloading")
	return Progress{}
}
