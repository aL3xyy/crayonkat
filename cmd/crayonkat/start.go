package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"golang.org/x/net/netutil"

	"github.com/aL3xyy/crayonkat"
	"github.com/aL3xyy/crayonkat/internal/files"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/status"
	"github.com/aL3xyy/crayonkat/internal/update"
	"github.com/aL3xyy/crayonkat/internal/visitor"
)

// start says how CrayonKat was started.
type start struct {
	window   bool // From the desktop, so it opens its own window.
	terminal bool // Someone can read what it prints.
	// leaveTerminal lets go of a terminal that's only borrowed, so closing that
	// or pressing Ctrl+C there doesn't stop a CrayonKat with its own window.
	leaveTerminal func()
}

// version is the git tag this was built from, like v0.1.0. In between tags
// Go makes up a longer one with the commit in it.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	return versionName(info.Main.Version)
}

func versionName(v string) string {
	if v == "" || v == "(devel)" {
		return "dev"
	}
	return v
}

// appFolder is where Windows programs keep their data. It's empty on other
// systems: there CrayonKat is started from a terminal, in a folder someone
// picked.
func appFolder() (string, error) {
	if runtime.GOOS != "windows" {
		return "", nil
	}
	local, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return "", err
	}
	return filepath.Join(local, "CrayonKat"), nil
}

// monitorsFile returns the full path of the monitors file. Everything else is
// saved next to it. Without the flag it's in the current folder if CrayonKat
// was used there before, and else in appFolder. A double-clicked download would
// otherwise leave its files all over the Downloads folder.
func monitorsFile(flag string, appFolder func() (string, error)) (string, error) {
	if flag != "" {
		return filepath.Abs(flag)
	}
	const name = "monitors.json"
	if exists(name) || exists("crayonkat.db") {
		return filepath.Abs(name)
	}
	app, err := appFolder()
	if err != nil {
		return "", err
	}
	if app == "" {
		return filepath.Abs(name)
	}
	if err := os.MkdirAll(app, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(app, name), nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// takePort opens addr. If a CrayonKat is running there, it returns the address
// of its page instead.
func takePort(ctx context.Context, addr string) (port heldPort, running string, err error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if running = alreadyRunning(ctx, addr); running != "" {
			return heldPort{}, running, nil
		}
		// One that was still stopping is gone by now.
		ln, err = net.Listen("tcp", addr)
	}
	if err != nil {
		return heldPort{}, "", err
	}
	return heldPort{ln.(*net.TCPListener)}, "", nil
}

// stopLimit is how long a CrayonKat that's on its way out can take at most.
const stopLimit = 10 * time.Second

// holdHistory makes sure that no other CrayonKat uses the history file. The
// port can't do that alone: a second one with another -addr gets its own. One
// that's still stopping gets some time to finish.
func holdHistory(ctx context.Context, dbFile string, wait time.Duration) (release func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		release, err := files.Lock(dbFile + ".lock")
		if err == nil {
			return release, nil
		}
		if !errors.Is(err, files.ErrLocked) {
			// Some network drives can't do this. It was never a reason to stop,
			// and what's really wrong shows when the history is opened.
			slog.Warn("can't make sure that only one CrayonKat uses the history", "file", dbFile, "err", err)
			return func() {}, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("CrayonKat is already running at another address and uses the same history, %s. Quit it first. To run both, give this one its own -monitors file in another folder", dbFile)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// settingsFiles lists the monitors file and what the dashboard saves next to it.
func settingsFiles(monitors string) []string {
	list := []string{monitors}
	dir := filepath.Dir(monitors)
	// Not filepath.Glob, which would read a [ in the folder's name as a pattern.
	entries, err := os.ReadDir(dir)
	if err != nil {
		slog.Warn("list the settings files", "err", err)
	}
	for _, e := range entries {
		if ok, _ := filepath.Match("crayonkat-*.json", e.Name()); ok && !e.IsDir() {
			list = append(list, filepath.Join(dir, e.Name()))
		}
	}
	return list
}

// explainHistory adds what to do when the history file is damaged, or when an
// update that failed left one that only the new version can read. With a copy
// from before the update, it never says to start empty: that deletes the copy.
func explainHistory(err error, path string) error {
	if backup := update.Backup(path); (errors.Is(err, history.ErrNewer) || history.Damaged(err)) && exists(backup) {
		return fmt.Errorf("the last update didn't work, and the history from before it couldn't be put back. It's safe in %s. To use it, move %s to another folder, and also the files with the same name and -wal or -shm at the end, if there are any. Then rename %s to %s and start CrayonKat again. Your monitors and settings stay. Details: %w", backup, path, filepath.Base(backup), filepath.Base(path), err)
	}
	if history.NoRoom(err) {
		return fmt.Errorf("the history file %s can't be read or written. The disk is probably full. Free up some space and start CrayonKat again. Nothing was deleted. Details: %w", path, err)
	}
	if history.CantOpen(err) {
		return fmt.Errorf("the history file %s, or one of the files CrayonKat needs next to it, can't be opened. Check that CrayonKat may write to this folder, and that the disk has room for new files. Nothing was deleted. Details: %w", path, err)
	}
	if !history.Damaged(err) {
		return err
	}
	return fmt.Errorf("the history file %s is damaged. CrayonKat hasn't deleted it. To start with an empty history, move this file to another folder and start CrayonKat again. Your monitors and settings stay. Details: %w", path, err)
}

// newServer is the web server for all pages.
func newServer(pages http.Handler) *http.Server {
	return &http.Server{
		Handler: pages,
		// So the dashboard can tell the other accounts on this PC apart.
		ConnContext: visitor.Remember,
		// Timeouts so a slow or stuck client can't hold a connection forever.
		// ReadTimeout ends once a request is here completely, so it doesn't stop
		// the tests on the Connection page, which take longer.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		// Short, so visitors who left make room for others (see maxVisitors).
		IdleTimeout: 15 * time.Second,
	}
}

// maxVisitors is how many connections the pages take at once. The next ones
// wait. Each is an open file, a system may allow only 1024 of them, and the
// checks need some too.
const maxVisitors = 500

func limitVisitors(port heldPort, most int) net.Listener {
	return visitor.Listen(netutil.LimitListener(port, most))
}

// pageOptions is what the pages show in every CrayonKat, with or without the
// dashboard. file is the monitors file.
func pageOptions(file string, db *history.DB, writer *history.Writer) status.Options {
	folder := filepath.Dir(file)
	return status.Options{
		History:   db,
		Saving:    writer,
		Version:   version(),
		Changelog: crayonkat.Changelog,
		Notices:   crayonkat.Notices,
		Folder:    folder,
		Pictures:  status.Pictures(filepath.Join(folder, "crayonkat-pictures")),
		Menu:      status.NewMenu(filepath.Join(folder, "crayonkat-menu.json")),
	}
}

// heldPort stays taken when the server closes it, until release. The last
// checks are saved after the server stopped, and the port is what keeps a
// second CrayonKat away from the history until then.
type heldPort struct{ *net.TCPListener }

// Close makes the server stop waiting for visitors, with a deadline that's
// already over.
func (p heldPort) Close() error { return p.SetDeadline(time.Unix(1, 0)) }

func (p heldPort) release() { _ = p.TCPListener.Close() }

// endSoon gives checks that are still running only this much longer once stop
// ends. They come back as canceled, not as down.
func endSoon(stop context.Context, grace time.Duration, check scheduler.CheckFunc) scheduler.CheckFunc {
	return func(ctx context.Context, m scheduler.Monitor) probe.Result {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(stop, func() { time.AfterFunc(grace, cancel) })()
		return check(ctx, m)
	}
}

// alreadyRunning returns the address of the CrayonKat that answers at addr,
// or nothing if it's another program.
func alreadyRunning(ctx context.Context, addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	url := "http://" + net.JoinHostPort(host, port)
	// The other one may have started a moment ago and still be loading, or
	// be on its way out.
	ctx, cancel := context.WithTimeout(ctx, stopLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.Header.Get("Server") != "CrayonKat" {
		return ""
	}
	return url
}
