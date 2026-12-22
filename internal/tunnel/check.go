package tunnel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const tickEvery = 2 * time.Second

// watch looks after the tunnel until ctx ends. each runs after every look.
func (e *engine) watch(ctx context.Context, each func()) {
	tick := time.NewTicker(tickEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			e.tick(now)
			if each != nil {
				each()
			}
		}
	}
}

// opens is nil if a website sees that the visit came through the tunnel. No dial
// means the way every program goes.
func opens(ctx context.Context, dial dialer) error {
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: dial, DisableKeepAlives: true}}
	var last error
	for range 3 {
		if last = opensOnce(ctx, &c); last == nil || ctx.Err() != nil {
			return last
		}
		time.Sleep(500 * time.Millisecond)
	}
	return last
}

func opensOnce(ctx context.Context, c *http.Client) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	if err != nil {
		return err
	}
	if !strings.Contains(string(b), "\nwarp=on") && !strings.Contains(string(b), "\nwarp=plus") {
		return errors.New("the website saw the normal connection")
	}
	return nil
}
