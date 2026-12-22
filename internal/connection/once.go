package connection

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/servers"
)

// atOnce is how many servers askAll asks at the same time. All 50 together
// would be a burst that a game on this line could notice.
const atOnce = 8

// Once pings each server a single time, for the list to pick one from. The
// ones that didn't answer before ctx is done are missing.
func (w *Watch) Once(ctx context.Context, list []servers.Server) (map[string]time.Duration, error) {
	done, err := w.oneSweep(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	found, err := w.askAll(ctx, list)
	if err != nil {
		return nil, err
	}
	rtts := make(map[string]time.Duration, len(found))
	for id, a := range found {
		rtts[id] = a.rtt
	}
	return rtts, nil
}

// oneSweep waits until nobody else pings the whole list. Call done after.
func (w *Watch) oneSweep(ctx context.Context) (done func(), err error) {
	select {
	case w.once <- struct{}{}:
		return func() { <-w.once }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// answer is the address of a server that answered, and how fast.
type answer struct {
	addr netip.Addr
	rtt  time.Duration
}

func (w *Watch) askAll(ctx context.Context, list []servers.Server) (map[string]answer, error) {
	todo := make(chan servers.Server, len(list))
	for _, s := range list {
		todo <- s
	}
	close(todo)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		found = make(map[string]answer, len(list))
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
						found[s.ID] = answer{addr, r.RTT}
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
