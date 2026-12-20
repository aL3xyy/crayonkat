package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/status"
)

func TestMonitorsFile(t *testing.T) {
	tests := []struct {
		name    string
		flag    string
		has     string // a file that's already in the current folder
		appData bool   // the system has a folder for program data
		want    string // "here/..." or "app/..."
	}{
		{"the flag wins", "my.json", "monitors.json", true, "here/my.json"},
		{"monitors in the current folder", "", "monitors.json", true, "here/monitors.json"},
		{"only a history in the current folder", "", "crayonkat.db", true, "here/monitors.json"},
		{"a fresh start on Windows", "", "", true, "app/monitors.json"},
		{"a fresh start elsewhere", "", "", false, "here/monitors.json"},
		{"no need for the app folder", "my.json", "", false, "here/my.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			here, app := t.TempDir(), ""
			t.Chdir(here)
			if tt.has != "" {
				if err := os.WriteFile(tt.has, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.appData {
				app = filepath.Join(t.TempDir(), "CrayonKat")
			}
			got, err := monitorsFile(tt.flag, func() (string, error) {
				if tt.flag != "" || tt.has != "" {
					return "", errors.New("%LocalAppData% is not defined")
				}
				return app, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			folder, name, _ := strings.Cut(tt.want, "/")
			wantDir := map[string]string{"here": here, "app": app}[folder]
			// Windows can write the same folder in two ways, so not as text.
			a, err := os.Stat(filepath.Dir(got))
			if err != nil {
				t.Fatalf("the folder isn't there: %v", err)
			}
			b, err := os.Stat(wantDir)
			if err != nil || !os.SameFile(a, b) || filepath.Base(got) != name {
				t.Errorf("monitorsFile = %s, want %s in %s", got, name, wantDir)
			}
		})
	}
}

func TestAlreadyRunning(t *testing.T) {
	ours := httptest.NewServer(status.Handler(status.NewStore(nil), status.Options{}))
	defer ours.Close()
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	nobody := httptest.NewServer(nil)
	nobody.Close()

	_, port, _ := strings.Cut(ours.Listener.Addr().String(), ":")
	tests := []struct {
		name, addr, want string
	}{
		{"CrayonKat", ours.Listener.Addr().String(), ours.URL},
		{"CrayonKat on every address", ":" + port, ours.URL},
		{"something else", other.Listener.Addr().String(), ""},
		{"nobody", nobody.Listener.Addr().String(), ""},
		{"not an address", "8080", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := alreadyRunning(t.Context(), tt.addr); got != tt.want {
				t.Errorf("alreadyRunning = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTakePort(t *testing.T) {
	first, _, err := takePort(t.Context(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := first.Addr().String()
	srv := &http.Server{Handler: status.Handler(status.NewStore(nil), status.Options{})}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(first) }()

	if _, running, err := takePort(t.Context(), addr); running != "http://"+addr || err != nil {
		t.Errorf("while it runs: %q, %v, want its address", running, err)
	}

	// The server is gone, but the program is still saving.
	if err := srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve = %v, want ErrServerClosed", err)
	}
	if ln, err := net.Listen("tcp", addr); err == nil {
		ln.Close()
		t.Error("the port is free before the program is done")
	}

	// Now it's done, while the second one is already waiting.
	const saving = 300 * time.Millisecond
	began := time.Now()
	time.AfterFunc(saving, first.release)
	second, running, err := takePort(t.Context(), addr)
	if running != "" || err != nil {
		t.Fatalf("after it stopped: %q, %v, want the port", running, err)
	}
	defer second.release()
	if waited := time.Since(began); waited < saving {
		t.Errorf("got the port after %v, before the first one was done", waited)
	}
}

func TestEndSoon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const grace = time.Second
		stop, closeWindow := context.WithCancel(t.Context())
		// A check that hangs until it's told to end.
		check := endSoon(stop, grace, func(ctx context.Context, _ scheduler.Monitor) probe.Result {
			<-ctx.Done()
			return probe.Result{Reason: probe.ReasonCanceled}
		})
		began := time.Now()
		time.AfterFunc(time.Minute, closeWindow)
		check(t.Context(), scheduler.Monitor{})
		if took := time.Since(began); took != time.Minute+grace {
			t.Errorf("the check ended after %v, want %v after the stop", took, grace)
		}
	})
}

func TestVersionName(t *testing.T) {
	for in, want := range map[string]string{
		"v0.1.0":  "v0.1.0",
		"(devel)": "dev",
		"":        "dev",
		"v0.1.1-0.20261219150416-0933efab1a7f+dirty": "v0.1.1-0.20261219150416-0933efab1a7f+dirty",
	} {
		if got := versionName(in); got != want {
			t.Errorf("versionName(%q) = %q, want %q", in, got, want)
		}
	}
}
