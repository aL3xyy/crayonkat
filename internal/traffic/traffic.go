// Package traffic fills the internet connection on purpose, to see what that
// does to the ping. It uses a lot of data, so only a button may start it.
package traffic

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// source is behind Cloudflare's own speed test. It needs no key today, but
	// nobody promised that to other programs, so it can end.
	source = "https://speed.cloudflare.com"
	// streams is how many transfers run at once. One alone often can't fill a
	// fast line.
	streams = 6
	// piece is how much one request moves. 100 MB gets refused.
	piece = 25_000_000
)

// Fill moves data in one direction until ctx is done or most bytes were moved,
// and counts them in moved. It only fails if all of its transfers did.
func Fill(ctx context.Context, up bool, most int64, moved *atomic.Int64) error {
	return fill(ctx, source, up, most, moved)
}

func fill(ctx context.Context, source string, up bool, most int64, moved *atomic.Int64) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &counter{moved: moved, most: most, full: cancel}
	// HTTP/2 would put all of them into one TCP connection.
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, Protocols: &protocols, MaxIdleConnsPerHost: streams, DisableCompression: true, TLSHandshakeTimeout: 5 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	var wg sync.WaitGroup
	errs := make([]error, streams)
	for i := range errs {
		wg.Go(func() {
			for errs[i] == nil {
				errs[i] = one(ctx, client, source, up, c)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil // That's how it normally ends.
	}
	return errors.Join(errs...)
}

func one(ctx context.Context, client *http.Client, source string, up bool, c *counter) error {
	method, path, body := http.MethodGet, "/__down", io.Reader(nil)
	if up {
		method, path, body = http.MethodPost, "/__up", &counted{io.LimitReader(zeros{}, piece), c}
	}
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("%s%s?bytes=%d", source, path, piece), body)
	if err != nil {
		return err
	}
	if up {
		req.ContentLength = piece
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", path, resp.Status)
	}
	in := io.Reader(resp.Body)
	if !up {
		in = &counted{in, c}
	}
	n, err := io.Copy(io.Discard, in)
	if err == nil && !up && n == 0 {
		return fmt.Errorf("%s: empty answer", path) // Or it would ask again without a pause.
	}
	return err
}

// counter ends everything once most bytes were moved.
type counter struct {
	moved *atomic.Int64
	most  int64
	full  func()
}

// counted counts what's read through it.
type counted struct {
	r io.Reader
	c *counter
}

func (c *counted) Read(p []byte) (int, error) {
	// full takes a moment to reach the others, and they shouldn't go on until then.
	if c.c.moved.Load() >= c.c.most {
		return 0, context.Canceled
	}
	n, err := c.r.Read(p)
	if c.c.moved.Add(int64(n)) >= c.c.most {
		c.c.full()
	}
	return n, err
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
