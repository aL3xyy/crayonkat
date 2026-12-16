// Command fakeserver is a stand-in target for load tests. Every request gets a
// 200 after a fixed delay, so the only thing that changes between runs is the
// scheduler under test, not some real site's mood.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"
)

func main() {
	// Use -addr :8080 to run this on another machine, so it doesn't compete
	// with the scheduler for the same CPU.
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on")
	delay := flag.Duration("delay", 500*time.Millisecond, "how long each response takes")
	flag.Parse()

	// Writing nothing sends 200 OK by default, so every check comes back UP.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(*delay)
	})
	fmt.Println("listening on", *addr, "delay", *delay)
	if err := http.ListenAndServe(*addr, handler); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
