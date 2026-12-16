// Command genmonitors writes a monitors file with n copies of one monitor, for
// load tests against cmd/fakeserver. It writes to a file instead of stdout
// because PowerShell's > saves UTF-16, which the JSON loader rejects.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
)

// monitor mirrors one entry of the monitors file. scheduler.Monitor can't be
// reused here: its Interval is a time.Duration, which JSON encodes as a raw
// nanosecond count instead of "30s".
type monitor struct {
	Name     string `json:"name"`
	Target   string `json:"target"`
	Interval string `json:"interval"`
}

func main() {
	n := flag.Int("n", 1000, "how many monitors")
	target := flag.String("target", "http://127.0.0.1:8080", "URL every monitor checks")
	interval := flag.String("interval", "30s", "check interval")
	out := flag.String("o", "load.json", "file to write")
	flag.Parse()

	if err := write(*out, *n, *target, *interval); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// write builds n monitors that all check the same target and saves them to path.
func write(path string, n int, target, interval string) error {
	monitors := make([]monitor, n)
	for i := range monitors {
		monitors[i] = monitor{Name: fmt.Sprintf("load-%d", i+1), Target: target, Interval: interval}
	}
	data, err := json.Marshal(monitors)
	if err != nil {
		return fmt.Errorf("encode monitors: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}
