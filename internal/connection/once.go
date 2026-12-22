package connection

import (
	"context"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

// atOnce is how many servers Once asks at the same time. All 50 together
// would be a burst that a game on this line could notice.
const atOnce = 8

// Once pings each server a single time, for the list to pick one from. The
// ones that didn't answer before ctx is done are missing.
func (w *Watch) Once(ctx context.Context, list []servers.Server) (map[string]time.Duration, error) {
	select {
	case w.once <- struct{}{}: // One of these at a time.
		defer func() { <-w.once }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	todo := make(chan servers.Server, len(list))
	for _, s := range list {
		todo <- s
	}
	close(todo)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		found = make(map[string]time.Duration, len(list))
	)
	defer wg.Wait()
	for range min(atOnce, len(list)) {
		p, err := w.open()
		if err != nil {
			return nil, err
		}
		wg.Go(func() {
			defer p.Close()
			for s := range todo {
				for _, addr := range s.Addresses[:min(len(s.Addresses), 2)] {
					if ctx.Err() != nil {
						return
					}
					if r, err := p.Ping(addr, answerWithin); err == nil {
						mu.Lock()
						found[s.ID] = r.RTT
						mu.Unlock()
						break
					}
				}
			}
		})
	}
	wg.Wait()
	return found, nil
}
