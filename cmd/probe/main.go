package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

type Result struct {
	URL        string
	Up         bool
	StatusCode int
	Err        error
}

func main() {
	// Make sure the user typed: probe check <url>
	if len(os.Args) != 3 || os.Args[1] != "check" {
		fmt.Fprintln(os.Stderr, "usage: probe check <url>")
		os.Exit(1)
	}

	url := os.Args[2]

	// Give up after 10s so a server that never answers can't hang the probe
	client := &http.Client{Timeout: 10 * time.Second}

	res := check(client, url)

	// No answer at all
	if res.Err != nil {
		fmt.Fprintln(os.Stderr, "DOWN", res.URL, res.Err)
		os.Exit(1)
	}

	// The server answered, but with an error code
	if !res.Up {
		fmt.Fprintln(os.Stderr, "DOWN", res.URL, res.StatusCode)
		os.Exit(1)
	}

	fmt.Println("UP", res.URL, res.StatusCode)
}

// check visits url once and reports what happened.
// It never prints or exits; that's main's job.
func check(client *http.Client, url string) Result {
	// Send the request
	resp, err := client.Get(url)
	if err != nil {
		return Result{URL: url, Err: err}
	}
	defer resp.Body.Close()

	// 200-399 means OK; 4xx/5xx means the site is broken
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return Result{URL: url, StatusCode: resp.StatusCode}
	}

	return Result{URL: url, Up: true, StatusCode: resp.StatusCode}
}
