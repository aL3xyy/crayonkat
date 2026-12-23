package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var client = &http.Client{
	Timeout: 10 * time.Second,
	// Following one could hand the address, and so the secret in it, to
	// another server.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// request sends body as JSON, or nothing when it's nil.
func request(ctx context.Context, method, address string, body map[string]any) (*http.Response, error) {
	var b []byte // Stays empty for a GET.
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CrayonKat")
	return client.Do(req)
}

// clean takes a secret out of an error. It's part of the address, and Go's
// errors show the whole address.
func clean(err error, secret string) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return errors.New("there was no answer in time. Check your internet connection")
		}
		err = ue.Err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "<secret>"))
}

// WaitError means that the receiver wants a break before the next message.
type WaitError struct {
	For time.Duration
	Err error
}

func (e *WaitError) Error() string { return e.Err.Error() }

func (e *WaitError) Unwrap() error { return e.Err }

// retryAfter adds the break that the receiver asked for in a header.
func retryAfter(resp *http.Response, err error) error {
	if wait := waitFor(resp.Header.Get("Retry-After"), time.Now()); wait > 0 {
		return &WaitError{For: wait, Err: err}
	}
	return err
}

// maxWait keeps a wrong answer from holding back alerts for days.
const maxWait = time.Hour

// waitFor reads a Retry-After header: seconds, or a date.
func waitFor(value string, now time.Time) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil {
		// Limited first, or a huge number would overflow.
		return time.Duration(min(max(seconds, 0), int(maxWait/time.Second))) * time.Second
	}
	at, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	return min(max(at.Sub(now), 0), maxWait)
}

// InvalidError says which setting is wrong, so the page can show it next to
// that field. Field is "webhook" (Discord), "slack", "token",
// "chat", "address", "topic", "ntfy-token", "down" or "up".
type InvalidError struct {
	Field string
	Err   error
}

func (e *InvalidError) Error() string { return e.Err.Error() }

func (e *InvalidError) Unwrap() error { return e.Err }
