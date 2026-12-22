package fusion

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"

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
type process struct {
	conn  net.Conn
	mu    sync.Mutex // For writing.
	ended chan struct{}
}

func (p *process) Send(o order) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return json.NewEncoder(p.conn).Encode(o)
}

// Close lets the helper put everything back. If it hangs, closing the
// connection is the last thing that can be done from here.
func (p *process) Close() {
	_ = p.Send(order{Quit: true})
	select {
	case <-p.ended:
	case <-time.After(8 * time.Second):
	}
	_ = p.conn.Close()
	<-p.ended
}

// startHelper opens a port only this machine can reach, starts the helper with
// admin rights and waits until it calls. The token shows it's the right one.
func startHelper(ctx context.Context, heard func(report), gone func()) (helper, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	token := rand.Text()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := runAsAdmin(exe, HelperFlag+" "+ln.Addr().String()+"/"+token); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(20 * time.Second)
	_ = ln.(*net.TCPListener).SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return nil, fmt.Errorf("the helper didn't answer: %w", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		lines := bufio.NewScanner(conn)
		var first report
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &first) != nil || subtle.ConstantTimeCompare([]byte(first.Token), []byte(token)) != 1 {
			_ = conn.Close() // Some other program.
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})
		p := &process{conn: conn, ended: make(chan struct{})}
		go func() {
			for lines.Scan() {
				var r report
				if json.Unmarshal(lines.Bytes(), &r) == nil {
					heard(r)
				}
			}
			_ = conn.Close()
			close(p.ended)
			gone()
		}()
		return p, nil
	}
}

// runAsAdmin starts exe after Windows asked. It returns when that's answered.
func runAsAdmin(exe, args string) error {
	folder, err := windows.GetSystemDirectory() // Not ours: Windows looks for DLLs there too.
	if err != nil {
		return err
	}
	var p [4]*uint16
	for i, s := range []string{"runas", exe, args, folder} {
		if p[i], err = windows.UTF16PtrFromString(s); err != nil {
			return err
		}
	}
	err = windows.ShellExecute(0, p[0], p[1], p[2], p[3], windows.SW_HIDE)
	if errors.Is(err, windows.ERROR_CANCELLED) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return ErrDeclined
	}
	return err
}
