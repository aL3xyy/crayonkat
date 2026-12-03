package probe

import (
	"context"
	"net/http"
	"time"
)

// Check does a single GET to url and tells you how it went.
// Timeouts are up to the caller, through ctx and the client.
func Check(ctx context.Context, client *http.Client, url string) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		// The URL itself is broken, so we never even reached the site.
		return Result{URL: url, Status: StatusUnknown, Err: err}
	}

	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start)
	if err != nil {
		// Nothing came back. Could be DNS, a refused connection or a timeout.
		return Result{URL: url, Status: StatusDown, Latency: latency, Err: err}
	}
	defer resp.Body.Close()

	res := Result{URL: url, StatusCode: resp.StatusCode, Latency: latency}
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		res.Status = StatusUp
	} else {
		res.Status = StatusDown
	}
	return res
}
