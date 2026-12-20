package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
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
	// be on its way out, which takes up to 9 seconds.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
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
