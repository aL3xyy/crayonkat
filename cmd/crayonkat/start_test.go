package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aL3xyy/crayonkat/internal/history"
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

// A visitor can announce a form and never send it. The server waits for it
// before it answers, with the finished page in memory, so that needs an end.
func TestServerSlowBody(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("page")) }))
	// The real limits, only faster. A missing one is 0 and stays missing.
	srv.ReadHeaderTimeout /= 50
	srv.ReadTimeout /= 50
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// It may answer first. What counts is that it hangs up.
	if _, err := io.Copy(io.Discard, conn); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the connection is still open")
	}
}

// Visitors who never read their answer keep their connections. Without a limit
// they take all the files that CrayonKat may open, and then every check fails.
func TestVisitorsAreLimited(t *testing.T) {
	port, _, err := takePort(t.Context(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer port.release()
	srv := newServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("page")) }))
	if srv.IdleTimeout == 0 || srv.IdleTimeout > 15*time.Second {
		t.Errorf("a visitor who does nothing keeps the connection for %v", srv.IdleTimeout)
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(limitVisitors(port, 2)) }()

	visit := func() net.Conn {
		conn, err := net.Dial("tcp", port.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	answered := func(conn net.Conn, wait time.Duration) bool {
		_ = conn.SetReadDeadline(time.Now().Add(wait))
		_, err := conn.Read(make([]byte, 1))
		return err == nil
	}
	first, second := visit(), visit()
	if !answered(first, 5*time.Second) || !answered(second, 5*time.Second) {
		t.Fatal("no answer below the limit")
	}
	third := visit()
	if answered(third, 200*time.Millisecond) {
		t.Error("more visitors than the limit")
	}
	first.Close()
	if !answered(third, 5*time.Second) {
		t.Error("no answer after another one left")
	}
	// Full or not, it has to stop.
	visit()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	select {
	case <-served:
	case <-ctx.Done():
		t.Error("it doesn't stop while it's full")
	}
}

func TestPageOptions(t *testing.T) {
	db, err := history.Open(t.Context(), filepath.Join(t.TempDir(), "crayonkat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	writer, err := db.StartWriter(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Stop(t.Context())
	opts := pageOptions("monitors.json", db, writer)
	if opts.History != db || opts.Saving != writer {
		t.Error("the dashboard can't say when the history isn't saved")
	}
	if opts.Notices == "" || opts.Changelog == "" {
		t.Error("no licenses or release notes")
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

// Another address isn't enough to run a second one: both would write into the
// same history, and every check would count twice.
func TestHoldHistory(t *testing.T) {
	db := filepath.Join(t.TempDir(), "crayonkat.db")
	release, err := holdHistory(t.Context(), db, 0)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := holdHistory(t.Context(), db, 100*time.Millisecond); err == nil {
		again()
		t.Error("a second one got it too")
	} else if !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), db) {
		t.Errorf("error = %q, want it to say what's wrong and where", err)
	}
	// Another history is fine, like before.
	if other, err := holdHistory(t.Context(), db+"2", 0); err != nil {
		t.Error(err)
	} else {
		other()
	}
	// Quit and started again right away: the first one is still saving.
	const saving = 300 * time.Millisecond
	began := time.Now()
	time.AfterFunc(saving, release)
	second, err := holdHistory(t.Context(), db, 10*time.Second)
	if err != nil {
		t.Fatalf("after the first one stopped: %v", err)
	}
	second()
	if waited := time.Since(began); waited < saving {
		t.Errorf("got it after %v, before the first one was done", waited)
	}
	// A disk that can't do this isn't a reason to stop. It worked before.
	if release, err := holdHistory(t.Context(), filepath.Join(t.TempDir(), "missing", "x.db"), 0); err != nil {
		t.Errorf("can't be locked: %v", err)
	} else {
		release()
	}
}

func TestSettingsFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a [b]") // Not a pattern.
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mine.json", "crayonkat-alerts.json", "crayonkat-menu.json", "crayonkat-alerts.json.damaged", "crayonkat.db", "other.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, path := range settingsFiles(filepath.Join(dir, "mine.json")) {
		if filepath.Dir(path) != dir {
			t.Errorf("%s isn't in the folder", path)
		}
		got = append(got, filepath.Base(path))
	}
	if want := []string{"mine.json", "crayonkat-alerts.json", "crayonkat-menu.json"}; !slices.Equal(got, want) {
		t.Errorf("settingsFiles = %v, want %v", got, want)
	}
}

func TestExplainFullDisk(t *testing.T) {
	raw, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "small.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1) // The limit is per connection.
	// SQLite's own way to act as if there's no more space.
	_, err = raw.Exec("PRAGMA max_page_count = 2; CREATE TABLE a (x); CREATE TABLE b (x); CREATE TABLE c (x)")
	if err == nil {
		t.Fatal("everything fit")
	}
	if got := explainHistory(err, "crayonkat.db"); !errors.Is(got, err) || !strings.Contains(got.Error(), "probably full") || !strings.Contains(got.Error(), "crayonkat.db") {
		t.Errorf("got %q", got)
	}
}

// A file system can have space left and still take no new files. SQLite needs
// one next to the history. A folder in its place fails the same way.
func TestExplainNoNewFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crayonkat.db")
	if err := os.MkdirAll(filepath.Join(path+"-journal", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := history.Open(t.Context(), path)
	if err == nil {
		t.Fatal("it opened")
	}
	if got := explainHistory(err, path); !errors.Is(got, err) || !strings.Contains(got.Error(), "new files") || !strings.Contains(got.Error(), path) {
		t.Errorf("got %q", got)
	}
}

func TestExplainHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crayonkat.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := history.Open(t.Context(), path)
	if got := explainHistory(err, path).Error(); !strings.Contains(got, "is damaged") || !strings.Contains(got, "move") || !strings.Contains(got, path) {
		t.Errorf("a damaged file: %s", got)
	}
	// An update that failed can leave a damaged one too. Starting with an empty
	// history would then delete the good copy, so that can't be the advice.
	backup := path + ".before-update"
	if err := os.WriteFile(backup, []byte("history"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := explainHistory(err, path).Error(); !strings.Contains(got, backup) || strings.Contains(got, "empty history") || !strings.Contains(got, "rename crayonkat.db.before-update to crayonkat.db") {
		t.Errorf("a damaged file with a copy: %s", got)
	}
	// Moving the file away wouldn't help here.
	full := errors.New("disk is full")
	if got := explainHistory(full, path); got != full {
		t.Errorf("another error became %q", got)
	}
}

// After an update that failed, the history can be one that only the new version
// can read. If the copy from before is still there, the message has to say so.
func TestExplainNewerHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crayonkat.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	_, newer := history.Open(t.Context(), path)
	if newer == nil {
		t.Fatal("opened a history from a newer version")
	}
	if got := explainHistory(newer, path); got != newer {
		t.Errorf("without a copy: %q, want only the error itself", got)
	}
	backup := path + ".before-update"
	if err := os.WriteFile(backup, []byte("history"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := explainHistory(newer, path); !errors.Is(got, newer) || !strings.Contains(got.Error(), backup) {
		t.Errorf("with a copy: %q, want it to name %s", got, backup)
	}
	other := errors.New("disk is full")
	if got := explainHistory(other, path); got != other {
		t.Errorf("another error became %q", got)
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
