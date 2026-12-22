package tunnel

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

const (
	// mtu is the smallest one IPv6 allows. It fits through nearly every network
	// with the tunnel's own part around it, and the WARP app uses it too.
	mtu = 1280

	serverName  = "engage.cloudflareclient.com"
	perPort     = 3 * time.Second // How long one port gets to answer.
	rounds      = 2               // Cloudflare leaves out an answer now and then.
	quietAfter  = 15 * time.Second
	handshakeOK = 200 * time.Second // WireGuard makes a new one every 2 minutes.
)

// ports are the ones Cloudflare listens on. Some networks block a few.
var ports = []int{2408, 500, 1701, 4500}

// findServer is Cloudflare's end of the tunnel. The address it always had does if
// the name can't be looked up.
func findServer(ctx context.Context) netip.Addr {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", serverName); err == nil && len(ips) > 0 {
		return ips[0].Unmap()
	}
	return netip.AddrFrom4([4]byte{162, 159, 192, 1})
}

// engine is WireGuard between a network adapter and Cloudflare.
type engine struct {
	dev    *device.Device
	peer   string // Its key, the way WireGuard writes it.
	server netip.Addr
	port   int // Which of ports.
	pin    func(conn.Bind)

	// For tick.
	rx, txThen uint64
	heardAt    time.Time
	movedAt    time.Time
	quiet      atomic.Bool
}

// connect returns once Cloudflare answered. pin chooses the adapter that the
// tunnel itself leaves by, so it never goes into itself.
func connect(ctx context.Context, t tun.Device, a account, server netip.Addr, pin func(conn.Bind)) (*engine, error) {
	if err := a.check(); err != nil {
		_ = t.Close()
		return nil, err
	}
	key, _ := keyBytes(a.Key)
	peer, _ := keyBytes(a.Peer)
	e := &engine{peer: hex.EncodeToString(peer), server: server, pin: pin}
	e.dev = device.NewDevice(t, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	err := e.dev.IpcSet("private_key=" + hex.EncodeToString(key) + "\n")
	if err == nil {
		err = e.dev.IpcSet(e.freshPeer())
	}
	if err == nil {
		err = e.dev.Up()
	}
	if err != nil {
		e.dev.Close()
		return nil, fmt.Errorf("start WireGuard: %w", err)
	}
	pin(e.dev.Bind())
	for range rounds * len(ports) {
		for until := time.Now().Add(perPort); time.Now().Before(until); {
			if !e.stats().shook.IsZero() {
				e.heardAt = time.Now()
				return e, nil
			}
			select {
			case <-ctx.Done():
				e.dev.Close()
				return nil, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		// As if it was new. Else WireGuard waits 5 seconds after its last try, and
		// this port would hardly get a chance.
		e.port = (e.port + 1) % len(ports)
		_ = e.dev.IpcSet(e.freshPeer())
	}
	e.dev.Close()
	return nil, errNoAnswer
}

func (e *engine) freshPeer() string {
	return fmt.Sprintf("replace_peers=true\npublic_key=%s\nendpoint=%s\npersistent_keepalive_interval=25\nallowed_ip=0.0.0.0/0\nallowed_ip=::/0\n", e.peer, e.endpoint())
}

func (e *engine) endpoint() string {
	return netip.AddrPortFrom(e.server, uint16(ports[e.port])).String()
}

func (e *engine) nextPort() {
	e.port = (e.port + 1) % len(ports)
	_ = e.dev.IpcSet("public_key=" + e.peer + "\nupdate_only=true\nendpoint=" + e.endpoint() + "\n")
	if p := e.lookupPeer(); p != nil {
		_ = p.SendHandshakeInitiation(false)
	}
}

func (e *engine) lookupPeer() *device.Peer {
	var key device.NoisePublicKey
	if key.FromHex(e.peer) != nil {
		return nil
	}
	return e.dev.LookupPeer(key)
}

type stats struct {
	rx, tx uint64
	shook  time.Time
}

func (e *engine) stats() stats {
	text, err := e.dev.IpcGet()
	if err != nil {
		return stats{}
	}
	return parseStats(text)
}

func parseStats(text string) stats {
	var s stats
	for l := range strings.Lines(text) {
		name, value, _ := strings.Cut(strings.TrimSpace(l), "=")
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n <= 0 {
			continue
		}
		switch name {
		case "rx_bytes":
			s.rx = uint64(n)
		case "tx_bytes":
			s.tx = uint64(n)
		case "last_handshake_time_sec":
			s.shook = time.Unix(n, 0)
		}
	}
	return s
}

// isQuiet is true if Cloudflare doesn't answer anymore.
func (e *engine) isQuiet(now time.Time, s stats) bool {
	if s.rx != e.rx {
		e.rx, e.txThen, e.heardAt = s.rx, s.tx, now
	}
	// A bit always goes out to keep the way open, and that gets no answer.
	asked := s.tx-e.txThen > 2000
	return asked && now.Sub(e.heardAt) > quietAfter || now.Sub(s.shook) > handshakeOK
}

// tick looks if Cloudflare still answers, and tries the next port if not. The
// network under it can be another one by now.
func (e *engine) tick(now time.Time) {
	e.pin(e.dev.Bind())
	quiet := e.isQuiet(now, e.stats())
	e.quiet.Store(quiet)
	if quiet && now.Sub(e.movedAt) > quietAfter {
		e.movedAt = now
		e.nextPort()
	}
}
