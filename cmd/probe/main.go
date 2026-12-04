package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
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
		fmt.Fprintln(os.Stderr, "usage: probe check <url>")
		return exitUnknown
	}
	url := args[1]

	// If someone hits Ctrl+C, cancel the request instead of just dying.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// Give up after 15s. The requirements doc calls that DOWN.
	client := &http.Client{Timeout: 15 * time.Second}

	res := probe.Check(ctx, client, url)

	// Print "-" when there's no reason, so the columns always line up for scripts.
	reason := res.Reason
	if reason == "" {
		reason = "-"
	}
	fmt.Println(res.Status, reason, res.StatusCode, res.URL, res.Latency.Round(time.Millisecond))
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
