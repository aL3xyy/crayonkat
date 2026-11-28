package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

// Result holds the outcome of a single check.
type Result struct {
	URL        string
	Up         bool
	StatusCode int
	Err        error
}

func main() {
	// Only one command for now: probe check <url>
	if len(os.Args) != 3 || os.Args[1] != "check" {
		fmt.Fprintln(os.Stderr, "usage: probe check <url>")
		os.Exit(1)
	}

	url := os.Args[2]

	// The default client has no timeout, so a stuck server would hang us forever.
	client := &http.Client{Timeout: 10 * time.Second}

	res := check(client, url)

	// Never got a response (DNS, connection, timeout, etc).
	if res.Err != nil {
		fmt.Fprintln(os.Stderr, "DOWN", res.URL, res.Err)
		os.Exit(1)
	}

	// Got a response, but not a healthy one.
	if !res.Up {
		fmt.Fprintln(os.Stderr, "DOWN", res.URL, res.StatusCode)
		os.Exit(1)
	}

	fmt.Println("UP", res.URL, res.StatusCode)
}

// check hits the URL once and returns what happened.
// Printing and exit codes are handled in main.
func check(client *http.Client, url string) Result {
	resp, err := client.Get(url)
	if err != nil {
		return Result{URL: url, Err: err}
	}
	defer resp.Body.Close()

	// Treat anything outside 200-399 as down.
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return Result{URL: url, StatusCode: resp.StatusCode}
	}

	return Result{URL: url, Up: true, StatusCode: resp.StatusCode}
}
