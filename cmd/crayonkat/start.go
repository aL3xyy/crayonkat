package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"
)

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
	// The other one may have started a moment ago and still be loading.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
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

// openBrowser opens url in the usual browser on Windows.
func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
