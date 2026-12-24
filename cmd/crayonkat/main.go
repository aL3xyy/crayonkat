// Command crayonkat checks every monitor in a JSON file on its own interval,
// forever, logs each result, saves it to a history file and serves a status
// page with the recent ones.
// Ctrl+C or SIGTERM stops it cleanly, and so does closing its window on Windows.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aL3xyy/crayonkat"
	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/dns"
	"github.com/aL3xyy/crayonkat/internal/fusion"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/online"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/provider"
	"github.com/aL3xyy/crayonkat/internal/riot"
	"github.com/aL3xyy/crayonkat/internal/routers"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/servers"
	"github.com/aL3xyy/crayonkat/internal/status"
	"github.com/aL3xyy/crayonkat/internal/tunnel"
	"github.com/aL3xyy/crayonkat/internal/update"
	"github.com/aL3xyy/crayonkat/internal/visitor"
)

func main() {
	// The copy that Net Fusion starts with admin rights. It does nothing else.
	if len(os.Args) == 3 && os.Args[1] == fusion.HelperFlag {
		if err := fusion.RunHelper(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	// And the one that changes the DNS.
	if len(os.Args) == 3 && os.Args[1] == dns.HelperFlag {
		if err := dns.RunHelper(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	// And the one with the tunnel.
	if len(os.Args) == 3 && os.Args[1] == tunnel.HelperFlag {
		if err := tunnel.RunHelper(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	how := startedHow()
	next, err := run(how, update.HowStarted())
	if err == nil && next != nil {
		// Everything is closed by now, so the new version can take over.
		err = next()
	}
	if err == nil {
		return
	}
	if how.terminal {
		fmt.Fprintln(os.Stderr, "error:", err)
	} else {
		showError(err)
	}
	os.Exit(1)
}

// run holds the real work, so every failure comes back as one error for main to print.
// next is what to do after it, if there's a new version to switch to.
func run(how start, updated update.Started) (next func() error, err error) {
	path := flag.String("monitors", "", "file with the monitors to check (default monitors.json in the current folder, or in %LocalAppData%\\CrayonKat on Windows)")
	dbPath := flag.String("db", "", "file that keeps the history (default crayonkat.db next to the monitors file)")
	workers := flag.Int("workers", 100, "how many checks can run at once")
	// Localhost by default, so the page is only public when someone chooses
	// that, e.g. -addr :8080.
	addr := flag.String("addr", "127.0.0.1:8080", "where to serve the status page")
	// Off by default for the same reason: a shared page shouldn't leak
	// addresses unless the owner says so.
	showLinks := flag.Bool("show-links", false, "link http(s) monitors to their site on the status page")
	// IPs, not names: a test that needs DNS would blame the internet for a
	// broken DNS. Empty turns the internet check off.
	internetHosts := flag.String("internet-hosts", online.DefaultHosts, "IP:port list to test when a check gets no answer, to tell a dead connection from a dead site (empty turns it off)")
	window := flag.Bool("window", how.window, "show CrayonKat in its own window. Closing it leaves CrayonKat running next to the clock, unless that is turned off in the settings (Windows only)")
	showVersion := flag.Bool("version", false, "print the version and stop")
	flag.Parse()
	if *showVersion {
		fmt.Println("CrayonKat", version())
		return nil, nil
	}
	hosts, err := online.ParseHosts(*internetHosts)
	if err != nil {
		return nil, fmt.Errorf("-internet-hosts: %w", err)
	}
	if *workers < 1 {
		return nil, errors.New("-workers must be at least 1")
	}

	// The full path goes in the log, so a typo in -monitors is easy to spot
	// when the dashboard saves somewhere unexpected.
	file, err := monitorsFile(*path, appFolder)
	if err != nil {
		return nil, err
	}
	monitors, err := scheduler.LoadFile(file)
	if err != nil {
		return nil, err
	}
	// Next to the monitors file, so one folder holds everything there is to
	// back up.
	if *dbPath == "" {
		*dbPath = filepath.Join(filepath.Dir(file), "crayonkat.db")
	}
	dbFile, err := filepath.Abs(*dbPath)
	if err != nil {
		return nil, err
	}

	// Ctrl+C (SIGINT) or a polite stop from kill, Docker or systemd (SIGTERM)
	// cancels ctx, which stops the scheduler and the status page.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// An update stops it too, and afterwards it matters which of them it was.
	ctx, stopFor := context.WithCancelCause(ctx)
	defer stopFor(nil)

	// The port comes before the history file. Only one program can have it, so
	// a second CrayonKat stops here and never touches the file of the first. A
	// taken port is also a plain startup error this way, instead of a monitor
	// that runs without its page. This only covers startup: if serving fails
	// later (rare, Go retries temporary errors), it's logged and the checks
	// keep running.
	ln, running, err := takePort(ctx, *addr)
	switch {
	case err != nil:
		return nil, fmt.Errorf("serve status page: %w", err)
	case running != "" && *window:
		return nil, showRunning(running)
	case running != "":
		return nil, fmt.Errorf("CrayonKat is already running at %s", running)
	}
	defer ln.release()
	visitors := visitor.Listen(ln)
	// After the port, so it's let go before it: whoever waits for the port finds
	// the history free.
	letGo, err := holdHistory(ctx, dbFile, stopLimit)
	if err != nil {
		return nil, err
	}
	defer letGo()
	// Only the copy that got the port: a second start ends right above.
	markRunning()

	// One result per line, as key=value pairs that are easy to read and grep.
	// On stdout, or in a file when there's no terminal to read it in.
	log := io.Writer(os.Stdout)
	if *window || !how.terminal {
		file, err := openLog(filepath.Join(filepath.Dir(file), "crayonkat.log"), logLimit)
		if err != nil {
			return nil, fmt.Errorf("open the log: %w", err)
		}
		defer file.Close()
		log = file
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(log, nil)))

	// One client shared by every HTTP check. Keep-alive is off so each check
	// does DNS, TCP and TLS from scratch like a real visitor, instead of reusing
	// a connection that could hide a DNS or certificate problem. Clone keeps
	// Go's defaults (proxy settings, HTTP/2) and changes only that.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true
	transport.DialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: ping.Around}).DialContext // The default but for Around.
	client := &http.Client{Transport: transport}
	// A check that gets no answer asks whether this machine is online at all.
	// If it isn't, the check is UNKNOWN, so a dead WiFi doesn't put fake
	// outages in the history or send alerts.
	internet := online.New(hosts, filepath.Join(filepath.Dir(file), "crayonkat-internet.json"))
	// The game servers people can add. Sends nothing until someone adds a
	// monitor for one, or presses Start on the Connection page.
	known := servers.New(filepath.Join(filepath.Dir(file), "crayonkat-servers.json"))
	watch := connection.New(filepath.Join(filepath.Dir(file), "crayonkat-connection.json"), known)
	check := func(ctx context.Context, m scheduler.Monitor) probe.Result {
		if strings.HasPrefix(m.Target, probe.GameScheme) {
			return internet.Explain(ctx, watch.Check(ctx, m.Target))
		}
		return internet.Explain(ctx, probe.CheckTarget(ctx, client, m.Target, m.Expect))
	}
	if *window {
		// Someone who quits wants it gone, and may open it again
		// right away. So no 5 seconds for a check that hangs.
		check = endSoon(ctx, time.Second, check)
	}

	// The store keeps recent results for the status page. Record only takes a
	// mutex for a moment, so it's safe to call from the scheduler's loop.
	store := status.NewStore(monitors)
	db, err := history.Open(ctx, dbFile)
	if err != nil {
		return nil, explainHistory(err, dbFile)
	}
	defer db.Close()
	// The last checks from before the restart, so the page doesn't start empty.
	err = db.Replay(ctx, monitors, status.HistorySize, func(m scheduler.Monitor, res probe.Result, at time.Time) {
		store.Record(m.Name, res, at)
	})
	if err != nil {
		return nil, explainHistory(err, dbFile)
	}
	writer, err := db.StartWriter(ctx, monitors)
	if err != nil {
		return nil, explainHistory(err, dbFile)
	}
	alerts, control, err := startAlerts(ctx, writer, dbFile, filepath.Join(filepath.Dir(file), "crayonkat-alerts.json"))
	if err != nil {
		return nil, err
	}
	// Dashboard saves reach the scheduler through this channel. A small
	// buffer so a save rarely waits for the loop at all.
	changes := make(chan []scheduler.Monitor, 8)
	onResult := func(m scheduler.Monitor, res probe.Result, finishedAt time.Time) {
		store.Record(m.Name, res, finishedAt)
		writer.Record(m, res, finishedAt)
	}

	// No login yet, so the dashboard is only on when nothing but this
	// machine can reach the server.
	opts := status.Options{
		ShowLinks: *showLinks,
		History:   db,
		Version:   version(),
		Changelog: crayonkat.Changelog,
		Folder:    filepath.Dir(file),
		Pictures:  status.Pictures(filepath.Join(filepath.Dir(file), "crayonkat-pictures")),
		Menu:      status.NewMenu(filepath.Join(filepath.Dir(file), "crayonkat-menu.json")),
	}
	if len(hosts) > 0 {
		opts.Internet = internet
	}
	// Only a plain release looks for a newer one. A build between tags would
	// always find one "newer" and nag whoever is working on CrayonKat. It
	// runs on servers too, where the log is the only place that says so.
	if v := version(); update.IsRelease(v) {
		w := update.NewWatcher(v, filepath.Join(filepath.Dir(file), "crayonkat-updates.json"))
		go w.Run(ctx)
		opts.Updates = w
		// Only for the app with its own window. Servers are updated by what
		// runs them, like Docker or systemd, and wouldn't like a program that
		// ends and starts another one.
		if *window {
			in, instErr := update.NewInstaller(ctx, w, updated, stopFor)
			if instErr != nil {
				return nil, instErr
			}
			opts.Install = in
			defer func() {
				if s := in.Staged(); s != nil && err == nil {
					next = func() error { return s.Run(dbFile, settingsFiles(file)...) }
				}
			}()
		}
	}
	keep := newBackground(filepath.Join(filepath.Dir(file), "crayonkat-background.json"))
	if *window && hasWindow() {
		opts.Background = keep
	}
	local := ln.Addr().(*net.TCPAddr).IP.IsLoopback()
	watched := make(chan struct{}) // Closed once the watch is done.
	var mixed *fusion.Fusion
	if local {
		opts.Alerts = control
		mixed = fusion.New(ctx, filepath.Join(filepath.Dir(file), "crayonkat-fusion.json"))
		mixed.OnSwitch(watch.Switching)
		// The normal way comes back before anything else ends, and also if
		// something below fails.
		defer mixed.Close()
		opts.Fusion = mixed
		if dns.Supported() {
			opts.DNS = dns.New(filepath.Join(filepath.Dir(file), "crayonkat-dns.json"), connection.LookUpTime)
		}
		if tunnel.Supported() {
			warp := tunnel.New(ctx, filepath.Join(filepath.Dir(file), "crayonkat-tunnel.json"))
			warp.OnSwitch(watch.Switching)
			warp.Refuse(func() error {
				if mixed.Status().State != fusion.Off {
					return errors.New("turn off Net Fusion first. Only one of them can send your traffic")
				}
				return nil
			})
			defer warp.Close() // Like Net Fusion, before anything else ends.
			opts.Tunnel = warp
		}
		watch.OnOutage(writer.NetOutage)
		watch.OnMinute(writer.NetMinute)
		watch.OnSession(writer.NetGame)
		go func() { defer close(watched); watch.Run(ctx) }()
		opts.Connection, opts.Servers, opts.Riot = watch, known, riot.New(ctx)
		opts.Provider = provider.New(ctx, filepath.Join(filepath.Dir(file), "crayonkat-provider.json"))
		opts.Near, opts.Router = provider.NewNear(ctx), provider.NewRouter(ctx)
		opts.Home = provider.NewHome(ctx)
		opts.Routers = routers.New(ctx, filepath.Join(filepath.Dir(file), "crayonkat-routers.json"))
		opts.Monitors = status.NewMonitors(file, monitors, func(list []scheduler.Monitor, renamed scheduler.Rename) error {
			// The history first, so it knows a new monitor before its first
			// result. It takes a rename even while stopping, because the
			// monitors file already has the new name.
			writer.SetMonitors(list, renamed)
			// The scheduler before the page: if CrayonKat is stopping, the page
			// must not show a list the scheduler never got.
			select {
			case changes <- list:
			case <-ctx.Done():
				return errors.New("CrayonKat is stopping")
			}
			store.SetMonitors(list, renamed)
			return nil
		})
	}
	srv := &http.Server{
		Handler: status.Handler(store, opts),
		// So the dashboard can tell the other accounts on this PC apart.
		ConnContext: visitor.Remember,
		// Timeouts so a slow or stuck client can't hold a connection forever.
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	go func() {
		if err := srv.Serve(visitors); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("status page stopped", "err", err)
		}
	}()

	// Stop the server at the same time as the scheduler's grace period, not
	// after it, so the whole stop stays under Docker's 10s. ctx is already
	// cancelled by then, so Shutdown gets its own deadline.
	serverStopped := make(chan struct{})
	go func() {
		defer close(serverStopped)
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			slog.Error("stop status page", "err", err)
		}
	}()

	logStart(ln.Addr().(*net.TCPAddr), file, dbFile, len(monitors), *workers, local)
	if *window {
		how.leaveTerminal()
		// Not ln.Addr: with -addr :8080 that's no address a page can be opened at.
		page := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
		if len(monitors) == 0 && local {
			page += "/admin"
		}
		go func() {
			// It's closed and no icon is left, so this does what Ctrl+C does.
			defer stop()
			ready := func() {
				if err := updated.Ready(ctx, version(), dbFile); err != nil {
					slog.Error("finish the update", "err", err)
				}
				// After every start, not just after an update: a copy that went
				// back to the old version puts the old number back too.
				fixAppsEntry(version())
			}
			if err := openWindow(ctx, page, filepath.Join(filepath.Dir(file), "crayonkat-window"), ready, keep, stop, status.NewQuick(opts)); err != nil {
				slog.Error("stopping, because there's no window", "err", err)
				if ctx.Err() == nil {
					showError(err)
				}
			}
		}()
	}
	scheduler.Run(ctx, monitors, *workers, check, onResult, changes)
	if mixed != nil {
		mixed.Close()
	}
	// Wait for a dashboard save that's still running, so its list change is
	// saved too. The server started stopping when the scheduler did, so this
	// adds no time.
	<-serverStopped
	// Run handed over its last result, so nothing calls Record anymore. The
	// alerts go first, so the history can note which ones went out. With the
	// scheduler's 5s before this, the whole stop stays under Docker's 10s.
	alertCtx, cancelAlerts := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancelAlerts()
	alerts.Stop(alertCtx)
	if local {
		<-watched // It may hand over the end of an outage. Takes a ping at most.
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := writer.Stop(saveCtx); err != nil {
		slog.Error("stop history", "err", err)
	}
	slog.Info("stopped")
	return nil, nil
}

// startAlerts starts the alerts with the settings from the environment or the
// dashboard. They can be off, and turned on later in the dashboard.
func startAlerts(ctx context.Context, writer *history.Writer, dbFile, path string) (*alert.Alerter, *alert.Control, error) {
	alerts := alert.Start(ctx, writer.AlertSent, writer.CertWarned)
	control, err := alert.NewControl(alerts, path)
	if err != nil {
		return nil, nil, fmt.Errorf("set up alerts: %w", err)
	}
	if err := writer.OnOutage(ctx, alerts.Notify); err != nil {
		return nil, nil, explainHistory(err, dbFile)
	}
	writer.OnCert(alerts.NotifyCert)
	settings := control.Settings()
	channel := settings.Channel
	switch {
	case control.Damaged():
		slog.Error("alerts off, because their settings file was damaged. Set them up again in the dashboard")
		return alerts, control, nil
	case channel == "":
		slog.Info("alerts off")
		return alerts, control, nil
	case settings.Paused:
		slog.Info("alerts paused in the dashboard", "channel", channel)
		return alerts, control, nil
	}
	// A typo should show up now, not during the first outage. In the
	// background, and only logged: without internet at the start, the checks
	// still have to run.
	go func() {
		err := control.Check(ctx)
		switch {
		case ctx.Err() != nil: // Stopped before the answer came.
		case err != nil:
			slog.Error("alerts may not work", "channel", channel, "err", err)
		default:
			slog.Info("alerts on", "channel", channel)
		}
	}()
	return alerts, control, nil
}

// logStart says where to open the pages. On a wildcard address like :8080 it
// lists the machine's network addresses too, so opening the page from a phone
// on the same WiFi needs no lookup.
func logStart(addr *net.TCPAddr, file, dbFile string, monitors, workers int, local bool) {
	slog.Info("started", "version", version(), "monitors", monitors, "workers", workers, "file", file, "history", dbFile)
	port := strconv.Itoa(addr.Port)
	if !addr.IP.IsUnspecified() {
		slog.Info("status page", "url", "http://"+net.JoinHostPort(addr.IP.String(), port))
	} else {
		ips, err := net.InterfaceAddrs()
		if err != nil {
			slog.Warn("list network addresses", "err", err)
		}
		for _, a := range ips {
			ip, ok := a.(*net.IPNet)
			// IPv4 only: those are the addresses people type into a phone.
			if ok && ip.IP.To4() != nil {
				slog.Info("status page", "url", "http://"+net.JoinHostPort(ip.IP.String(), port))
			}
		}
	}
	if !local {
		slog.Info("dashboard off: the page is open to other devices and there's no login yet, so edit monitors in the file")
		return
	}
	dashboard := "http://" + net.JoinHostPort(addr.IP.String(), port) + "/admin"
	if monitors == 0 {
		slog.Info("no monitors yet, add some in the dashboard", "url", dashboard)
		return
	}
	slog.Info("dashboard", "url", dashboard)
}
