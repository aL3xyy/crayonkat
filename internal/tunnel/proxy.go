package tunnel

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

type dialer func(ctx context.Context, network, addr string) (net.Conn, error)

const (
	proxyGreet = 10 * time.Second // To say where to.
	proxyDial  = 15 * time.Second
	proxyMost  = 1024 // Connections at once.
)

// proxy takes SOCKS5 and HTTP on the same port, only from this PC.
type proxy struct {
	ln     net.Listener
	dial   dialer
	most   int // Connections at once.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// client is one connection to the proxy.
type client struct {
	net.Conn
	ctx   context.Context // Ends everything about it, also the way to the site.
	end   context.CancelFunc
	start time.Time
	moved atomic.Int64 // When it last sent or got something, as time since start.
}

func (c *client) touch()          { c.moved.Store(int64(time.Since(c.start))) }
func (c *client) last() time.Time { return c.start.Add(time.Duration(c.moved.Load())) }

// noting tells the client about everything that's read. It hides what else r
// can do, or io.Copy would go around it.
type noting struct {
	r io.Reader
	c *client
}

func (n noting) Read(b []byte) (int, error) {
	size, err := n.r.Read(b)
	n.c.touch()
	return size, err
}

func newProxy(addr string, dial dialer, most int) (*proxy, error) {
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, err
	}
	p := &proxy{ln: ln, dial: dial, most: most}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.wg.Go(p.serve)
	return p, nil
}

func (p *proxy) addr() string { return p.ln.Addr().String() }

func (p *proxy) Close() {
	p.cancel()
	_ = p.ln.Close()
	p.wg.Wait()
}

func (p *proxy) serve() {
	var mu sync.Mutex
	clients := make(map[*client]struct{})
	for {
		conn, err := p.ln.Accept()
		if p.ctx.Err() != nil {
			return
		}
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		c := &client{Conn: conn, start: time.Now()}
		c.ctx, c.end = context.WithCancel(p.ctx)
		mu.Lock()
		// The place comes from the one that's been quiet the longest. A time
		// limit would also end the connections that are quiet on purpose, like
		// SSH, while there's plenty of room.
		if len(clients) >= p.most {
			quiet := slices.MinFunc(slices.Collect(maps.Keys(clients)), func(a, b *client) int { return a.last().Compare(b.last()) })
			delete(clients, quiet)
			quiet.end()
		}
		clients[c] = struct{}{}
		mu.Unlock()
		p.wg.Go(func() {
			defer func() {
				mu.Lock()
				defer mu.Unlock()
				delete(clients, c)
			}()
			defer c.end()
			defer c.Close()
			stop := context.AfterFunc(c.ctx, func() { _ = c.Close() })
			defer stop()
			_ = c.SetDeadline(time.Now().Add(proxyGreet))
			in := bufio.NewReader(c)
			first, err := in.Peek(1)
			if err != nil {
				return
			}
			if first[0] == 5 {
				p.socks(c, in)
				return
			}
			p.http(c, in)
		})
	}
}

func (p *proxy) connect(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, proxyDial)
	defer cancel()
	return p.dial(ctx, "tcp", addr)
}

// socks is RFC 1928 without a password, and only for TCP.
func (p *proxy) socks(c *client, in *bufio.Reader) {
	say := func(code byte) { _, _ = c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}) }
	var head [2]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return
	}
	if _, err := in.Discard(int(head[1])); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}
	var req [4]byte
	if _, err := io.ReadFull(in, req[:]); err != nil || req[0] != 5 {
		return
	}
	var host string
	size := map[byte]int{1: 4, 4: 16}[req[3]]
	if req[3] == 3 {
		n, err := in.ReadByte()
		if err != nil {
			return
		}
		size = int(n)
	}
	if size == 0 {
		say(8) // No such kind of address.
		return
	}
	b := make([]byte, size+2)
	if _, err := io.ReadFull(in, b); err != nil {
		return
	}
	if req[3] == 3 {
		host = string(b[:size])
	} else {
		a, _ := netip.AddrFromSlice(b[:size])
		host = a.String()
	}
	if req[1] != 1 {
		say(7) // Only connecting.
		return
	}
	out, err := p.connect(c.ctx, net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(b[size:])))))
	if err != nil {
		_ = c.SetDeadline(time.Now().Add(proxyGreet))
		say(4) // Can't be reached.
		return
	}
	defer out.Close()
	_ = c.SetDeadline(time.Time{})
	say(0)
	p.join(c, in, out)
}

func (p *proxy) http(c *client, in *bufio.Reader) {
	say := func(code int) {
		_ = c.SetDeadline(time.Now().Add(proxyGreet))
		fmt.Fprintf(c, "HTTP/1.1 %d %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", code, http.StatusText(code))
	}
	req, err := http.ReadRequest(in)
	if err != nil {
		say(http.StatusBadRequest)
		return
	}
	if req.Method == http.MethodConnect {
		out, err := p.connect(c.ctx, req.Host)
		if err != nil {
			say(http.StatusBadGateway)
			return
		}
		defer out.Close()
		_ = c.SetDeadline(time.Time{})
		if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			return
		}
		p.join(c, in, out)
		return
	}
	if req.URL.Scheme != "http" || req.URL.Host == "" {
		say(http.StatusBadRequest) // Someone opened it like a website.
		return
	}
	port := req.URL.Port()
	if port == "" {
		port = "80"
	}
	out, err := p.connect(c.ctx, net.JoinHostPort(req.URL.Hostname(), port))
	if err != nil {
		say(http.StatusBadGateway)
		return
	}
	defer out.Close()
	stop := context.AfterFunc(c.ctx, func() { _ = out.Close() })
	defer stop()
	for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Keep-Alive"} {
		req.Header.Del(h)
	}
	_ = c.SetDeadline(time.Time{})
	req.Close = true // One request for each connection, that's simplest.
	// Without a body it has to stay http.NoBody, or it goes out as an empty upload.
	if req.ContentLength != 0 {
		req.Body = struct {
			io.Reader
			io.Closer
		}{noting{req.Body, c}, req.Body}
	}
	if err := req.Write(out); err != nil {
		say(http.StatusBadGateway)
		return
	}
	_, _ = io.Copy(c.Conn, noting{out, c})
}

// join copies both ways until both are done.
func (p *proxy) join(c *client, in io.Reader, out net.Conn) {
	stop := context.AfterFunc(c.ctx, func() { _ = out.Close() })
	defer stop()
	var wg sync.WaitGroup
	wg.Go(func() { _, err := io.Copy(out, noting{in, c}); finish(out, c.Conn, err) })
	_, err := io.Copy(c.Conn, noting{out, c})
	finish(c.Conn, out, err)
	wg.Wait()
}

// finish says "nothing more comes" to one side, and the other may go on. After an
// error both are done.
func finish(to, from net.Conn, err error) {
	half, ok := to.(interface{ CloseWrite() error })
	if err != nil || !ok || half.CloseWrite() != nil {
		_ = to.Close()
		_ = from.Close()
	}
}

// proxyRun is the local proxy with a tunnel of its own.
type proxyRun struct {
	proxy  *proxy
	engine *engine
	stop   context.CancelFunc
	done   chan struct{}
}

func startProxy(ctx context.Context, a account, _ Mode, _ func(error)) (running, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	dns := make([]netip.Addr, len(cloudflareDNS))
	for i, s := range cloudflareDNS {
		dns[i] = netip.MustParseAddr(s)
	}
	t, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(a.V4), netip.MustParseAddr(a.V6)}, dns, mtu)
	if err != nil {
		return nil, err
	}
	e, err := connect(ctx, t, a, findServer(ctx), func(conn.Bind) {}) // No routes change, so any way is fine.
	if err != nil {
		return nil, err
	}
	if err := opens(ctx, stack.DialContext); err != nil {
		e.dev.Close()
		return nil, errNoInternet
	}
	p, err := newProxy(ProxyAddr, stack.DialContext, proxyMost)
	if err != nil {
		e.dev.Close()
		return nil, errors.New("another program uses " + ProxyAddr + " already. It may be the WARP app")
	}
	ticking, stop := context.WithCancel(context.Background())
	r := &proxyRun{proxy: p, engine: e, stop: stop, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		e.watch(ticking, nil)
	}()
	return r, nil
}

func (r *proxyRun) SetMode(Mode) error { return errNoMode }
func (r *proxyRun) Quiet() bool        { return r.engine.quiet.Load() }

func (r *proxyRun) Close() {
	r.stop()
	<-r.done
	r.proxy.Close()
	r.engine.dev.Close()
}
