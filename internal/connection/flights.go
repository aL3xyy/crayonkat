package connection

import (
	"net/netip"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/ping"
)

// flights are the pings on their way. With two at once to the same address,
// one answer gets lost, and that would look like a bad connection. So whoever
// asks second waits for the first one's answer and takes that.
type flights struct {
	mu sync.Mutex
	to map[netip.Addr]*flight
}

type flight struct {
	done  chan struct{} // Closed when the other two are set.
	reply ping.Reply
	err   error
}

func (f *flights) ping(p pinger, addr netip.Addr) (ping.Reply, error) {
	f.mu.Lock()
	if other := f.to[addr]; other != nil {
		f.mu.Unlock()
		<-other.done
		return other.reply, other.err
	}
	mine := &flight{done: make(chan struct{})}
	if f.to == nil {
		f.to = map[netip.Addr]*flight{}
	}
	f.to[addr] = mine
	f.mu.Unlock()

	mine.reply, mine.err = p.Ping(addr, answerWithin)
	f.mu.Lock()
	delete(f.to, addr)
	f.mu.Unlock()
	close(mine.done)
	return mine.reply, mine.err
}
