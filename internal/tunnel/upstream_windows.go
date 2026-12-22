package tunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

// overHTTPS asks Cloudflare over one HTTPS connection that stays open.
func overHTTPS() func(context.Context, []byte) ([]byte, error) {
	t := &http.Transport{
		// The name needs no DNS, its addresses are known.
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialAny(ctx, network, "443")
		},
		ForceAttemptHTTP2: true,
		IdleConnTimeout:   time.Minute,
		// Notices a connection that died with the WiFi it was on.
		HTTP2: &http.HTTP2Config{SendPingTimeout: 5 * time.Second, PingTimeout: 3 * time.Second},
	}
	return func(ctx context.Context, query []byte) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://cloudflare-dns.com/dns-query", bytes.NewReader(query))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		res, err := t.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, errors.New("the DNS answered with " + res.Status)
		}
		return io.ReadAll(io.LimitReader(res.Body, 64<<10))
	}
}

// overTLS asks Cloudflare over a few TLS connections that stay open.
func overTLS() func(context.Context, []byte) ([]byte, error) {
	idle := make(chan net.Conn, 8)
	once := func(ctx context.Context, c net.Conn, query []byte) ([]byte, error) {
		if until, ok := ctx.Deadline(); ok {
			_ = c.SetDeadline(until)
		}
		err := writeMessage(c, query)
		var reply []byte
		if err == nil {
			reply, err = readMessage(c)
		}
		if err != nil {
			_ = c.Close()
			return nil, err
		}
		select {
		case idle <- c:
		default:
			_ = c.Close()
		}
		return reply, nil
	}
	return func(ctx context.Context, query []byte) ([]byte, error) {
		for {
			select {
			case c := <-idle:
				// The server closes them after a while, that's no failure. Dead ones
				// must not use up all the time.
				quick, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				reply, err := once(quick, c, query)
				cancel()
				if err == nil {
					return reply, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			default:
			}
			raw, err := dialAny(ctx, "tcp", "853")
			if err != nil {
				return nil, err
			}
			c := tls.Client(raw, &tls.Config{ServerName: "one.one.one.one"})
			if err := c.HandshakeContext(ctx); err != nil {
				_ = raw.Close()
				return nil, err
			}
			return once(ctx, c, query)
		}
	}
}

func dialAny(ctx context.Context, network, port string) (net.Conn, error) {
	var errs []error
	for _, a := range cloudflareDNS {
		c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, net.JoinHostPort(a, port))
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}
