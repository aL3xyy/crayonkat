package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// Exit codes follow the Nagios convention, which most monitoring tools already understand.
const (
	exitUp       = 0
	exitDegraded = 1
	exitDown     = 2
	exitUnknown  = 3
)

func main() {
	os.Exit(run(os.Args[1:]))
}

// run does the actual work and hands back an exit code.
// It lives outside main because os.Exit skips defers, and run's defers need to fire.
func run(args []string) int {
	if len(args) != 2 || args[0] != "check" {
		fmt.Fprintln(os.Stderr, "usage: probe check <url | tcp://host:port | dns://host | tls://host:port>")
		return exitUnknown
	}
	target := args[1]

	// On Ctrl+C (SIGINT) or a polite stop from kill or Docker (SIGTERM), cancel the check instead of just dying.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Give up after 15s, whatever the kind of check. The requirements doc calls that DOWN.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	res := check(ctx, target)

	// Print "-" when there's no reason, so the columns always line up for scripts.
	reason := res.Reason
	if reason == "" {
		reason = "-"
	}
	fields := []any{res.Status, reason, res.StatusCode, res.Target, res.Latency.Round(time.Millisecond)}
	if !res.CertExpiry.IsZero() {
		// Only TLS checks read a cert. Keeping it last means the first 5 columns never move.
		fields = append(fields, "expires="+res.CertExpiry.Format(time.DateOnly))
	}
	fmt.Println(fields...)
	if res.Err != nil {
		fmt.Fprintln(os.Stderr, "error:", res.Err)
	}
	return exitCode(res.Status)
}

// exitCode maps a check status to the exit code scripts will see.
func exitCode(s probe.Status) int {
	switch s {
	case probe.StatusUp:
		return exitUp
	case probe.StatusDegraded:
		return exitDegraded
	case probe.StatusDown:
		return exitDown
	default:
		return exitUnknown
	}
}

// check runs the right kind of check for target, picked by its scheme.
func check(ctx context.Context, target string) probe.Result {
	scheme, rest, _ := strings.Cut(target, "://")
	switch scheme {
	case "tcp":
		return probe.CheckTCP(ctx, rest)
	case "dns":
		return probe.CheckDNS(ctx, rest)
	case "tls":
		// A zero Dialer trusts the system's certificate authorities, like a browser.
		return probe.CheckTLS(ctx, &tls.Dialer{}, rest)
	default:
		// The timeout comes from ctx, so the client doesn't need its own.
		return probe.Check(ctx, &http.Client{}, target)
	}
}
