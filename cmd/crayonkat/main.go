// Command crayonkat checks every monitor in a JSON file on its own interval,
// forever, and logs each result. Ctrl+C or SIGTERM stops it cleanly.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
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
	// cancels ctx, which stops the scheduler.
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

	slog.Info("started", "monitors", len(monitors), "workers", *workers)
	scheduler.Run(ctx, monitors, *workers, check)
	slog.Info("stopped")
	return nil
}
