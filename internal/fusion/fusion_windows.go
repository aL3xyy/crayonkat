package fusion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/game"
	"github.com/aL3xyy/crayonkat/internal/netmerge/engine"
	"github.com/aL3xyy/crayonkat/internal/netmerge/nics"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/traffic"
)

// New is a Net Fusion that's off. path is where the last speed test is saved.
func New(ctx context.Context, path string) *Fusion {
	l := &lister{}
	return newFusion(ctx, path, &system{
		links:  l.links,
		start:  startHelper,
		vpn:    vpnOn,
		games:  game.Running,
		around: pingAround,
		fill:   fill,
	})
}

// vpnOn is whether another tunnel has the traffic. Two of them would take it
// from each other.
func vpnOn() bool {
	r, err := ping.RouteTo(netip.AddrFrom4([4]byte{1, 1, 1, 1}))
	return err == nil && r.Tunnel
}

// pingAround sends CrayonKat's own pings over the adapter Windows would use
// without Net Fusion.
func pingAround(yes bool) {
	if !yes {
		ping.Via(netip.Addr{}, 0)
		return
	}
	if from, index, err := ping.OwnAddress(netip.AddrFrom4([4]byte{1, 1, 1, 1})); err == nil {
		ping.Via(from, index)
	}
}

// lister finds the connections, and their speed from how far Windows' byte
// counters went since the last time.
type lister struct {
	mu   sync.Mutex
	last map[int]counted
}

type counted struct {
	in, out uint64
	at      time.Time
}

func (l *lister) links() ([]Link, error) {
	found, err := nics.DiscoverNics(nil, nil)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	next, links := map[int]counted{}, make([]Link, 0, len(found))
	for _, n := range found {
		link := toLink(n)
		link.Works = true
		if in, out, ok := nics.Octets(n.Index); ok {
			now := counted{in, out, time.Now()}
			if was, ok := l.last[n.Index]; ok && in >= was.in && out >= was.out {
				if took := now.at.Sub(was.at).Seconds(); took > 0 {
					link.Down, link.Up = mbps(float64(in-was.in)/took), mbps(float64(out-was.out)/took)
				}
			}
			next[n.Index] = now
		}
		links = append(links, link)
	}
	l.last = next
	return links, nil
}

func toLink(n nics.Nic) Link {
	l := Link{Name: n.Name, Kind: string(n.Kind), Gateway: n.Gateway}
	if n.IP != nil {
		l.IP = n.IP.String()
	}
	return l
}

func mbps(bytesPerSecond float64) float64 { return bytesPerSecond * 8 / 1e6 }

// fill downloads over one connection, or over all of them. While Net Fusion is on,
// all of them is simply the way every program goes.
func fill(ctx context.Context, p part, moved func(int64)) error {
	var count atomic.Int64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				moved(count.Load())
			}
		}
	})
	defer func() { close(stop); wg.Wait(); moved(count.Load()) }()

	if p.link == together && p.live {
		return traffic.FillOver(ctx, nil, p.up, p.streams, p.most, &count)
	}
	found, err := nics.DiscoverNics(nil, nil)
	if err != nil {
		return err
	}
	use := found[:0]
	for _, f := range found {
		if p.link == together || f.Name == p.link {
			use = append(use, f)
		}
	}
	if len(use) == 0 {
		return fmt.Errorf("%s is gone", p.link)
	}
	sched := engine.NewScheduler(use)
	sched.SetSpeeds(engineSpeeds(p.speeds))
	b := engine.NewBalancer(sched)
	return traffic.FillOver(ctx, func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
		if err != nil {
			return nil, err
		}
		number, err := net.LookupPort("tcp", port)
		if err != nil {
			return nil, err
		}
		return b.DialPinned(ctx, ips[0].Unmap().String(), number)
	}, p.up, p.streams, p.most, &count)
}

func engineSpeeds(speeds map[string]speed) map[string]engine.Speed {
	out := make(map[string]engine.Speed, len(speeds))
	for name, v := range speeds {
		out[name] = engine.Speed(v)
	}
	return out
}

// process is the running helper.
type process struct{ *elevate.Helper }

func (p process) Send(o order) error { return p.Helper.Send(o) }
func (p process) Close()             { p.Helper.Close(order{Quit: true}) }

func startHelper(ctx context.Context, heard func(report), gone func()) (helper, error) {
	h, err := elevate.Start(ctx, HelperFlag, func(line []byte) {
		var r report
		if json.Unmarshal(line, &r) == nil {
			heard(r)
		}
	}, gone)
	if errors.Is(err, elevate.ErrDeclined) {
		return nil, ErrDeclined
	}
	if err != nil {
		return nil, err
	}
	return process{h}, nil
}
