// Command crayonkat checks every monitor in a JSON file on its own interval,
// forever, logs each result and serves a status page with the recent ones.
// Ctrl+C or SIGTERM stops it cleanly.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/status"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// run holds the real work, so every failure comes back as one error for main to print.
func run() error {
	path := flag.String("monitors", "monitors.json", "file with the monitors to check")
	workers := flag.Int("workers", 100, "how many checks can run at once")
	// Localhost by default, so the page is only public when someone chooses
	// that, e.g. -addr :8080.
	addr := flag.String("addr", "127.0.0.1:8080", "where to serve the status page")
	// Off by default for the same reason: a shared page shouldn't leak
	// addresses unless the owner says so.
	showLinks := flag.Bool("show-links", false, "link http(s) monitors to their site on the status page")
	flag.Parse()
	if *workers < 1 {
		return errors.New("-workers must be at least 1")
	}

	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	monitors, err := scheduler.Load(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("load %s: %w", *path, err)
	}

	// One result per line on stdout, as key=value pairs that are easy to read and grep.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))

	// Ctrl+C (SIGINT) or a polite stop from kill, Docker or systemd (SIGTERM)
	// cancels ctx, which stops the scheduler and the status page.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// One client shared by every HTTP check. Keep-alive is off so each check
	// does DNS, TCP and TLS from scratch like a real visitor, instead of reusing
	// a connection that could hide a DNS or certificate problem. Clone keeps
	// Go's defaults (proxy settings, HTTP/2) and changes only that.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableKeepAlives = true
	client := &http.Client{Transport: transport}
	check := func(ctx context.Context, target string) probe.Result {
		return probe.CheckTarget(ctx, client, target)
	}

	// The store keeps recent results for the status page. Record only takes a
	// mutex for a moment, so it's safe to call from the scheduler's loop.
	store := status.NewStore(monitors)
	onResult := func(m scheduler.Monitor, res probe.Result, finishedAt time.Time) {
		store.Record(m.Name, res, finishedAt)
	}

	// Open the port before any check runs, so a taken port is a plain startup
	// error instead of a monitor that runs without its page. This only covers
	// startup: if serving fails later (rare, Go retries temporary errors), it's
	// logged and the checks keep running.
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("serve status page: %w", err)
	}
	srv := &http.Server{
		Handler: status.Handler(store, *showLinks),
		// Timeouts so a slow or stuck client can't hold a connection forever.
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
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

	slog.Info("started", "monitors", len(monitors), "workers", *workers, "page", "http://"+ln.Addr().String())
	scheduler.Run(ctx, monitors, *workers, check, onResult)
	<-serverStopped
	slog.Info("stopped")
	return nil
}
