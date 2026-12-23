package dns

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const tryWithin = 4 * time.Second

// tryServer looks up a name, to know if the server answers on this network. No roots means the ones of this PC.
func tryServer(ctx context.Context, s server, roots *x509.CertPool) error {
	ctx, cancel := context.WithTimeout(ctx, tryWithin)
	defer cancel()
	query, err := (&dnsmessage.Message{
		Header:    dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}).Pack()
	if err != nil {
		return err
	}
	var reply []byte
	switch s.how() {
	case TLS:
		reply, err = askTLS(ctx, s, query, roots)
	case HTTPS:
		reply, err = askHTTPS(ctx, s, query, roots)
	case UDP:
		reply, err = askUDP(ctx, netip.AddrPortFrom(s.addr, 53).String(), query)
	}
	if err != nil {
		return err
	}
	var m dnsmessage.Message
	if err := m.Unpack(reply); err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	if !m.Response || m.RCode != dnsmessage.RCodeSuccess || len(m.Answers) == 0 {
		return fmt.Errorf("it answered with %v", m.RCode)
	}
	return nil
}

func askTLS(ctx context.Context, s server, query []byte, roots *x509.CertPool) ([]byte, error) {
	name, port := s.tlsHost()
	d := tls.Dialer{Config: &tls.Config{ServerName: name, RootCAs: roots}}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(s.addr.String(), strconv.Itoa(int(port))))
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if until, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(until)
	}
	// Like over TCP, each message comes after its length.
	if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(query))), query...)); err != nil {
		return nil, err
	}
	var n [2]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return nil, err
	}
	reply := make([]byte, binary.BigEndian.Uint16(n[:]))
	_, err = io.ReadFull(c, reply)
	return reply, err
}

func askHTTPS(ctx context.Context, s server, query []byte, roots *x509.CertPool) ([]byte, error) {
	t := &http.Transport{
		// The name in the address needs no DNS, the server's IP is known.
		DialContext: func(ctx context.Context, network, to string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(to)
			if err != nil {
				return nil, err
			}
			return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(s.addr.String(), port))
		},
		TLSClientConfig:   &tls.Config{RootCAs: roots},
		ForceAttemptHTTP2: true, // Some answer nothing else.
	}
	defer t.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.way, bytes.NewReader(query))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := t.RoundTrip(req) // Follows no redirect: a login page isn't an answer.
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("it answered with " + resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<10))
}

// askUDP asks the usual way. A packet can get lost, so it asks again every second.
func askUDP(ctx context.Context, to string, query []byte) ([]byte, error) {
	c, err := (&net.Dialer{}).DialContext(ctx, "udp", to)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	buf := make([]byte, 4096)
	for {
		if _, err := c.Write(query); err != nil {
			return nil, err
		}
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		n, err := c.Read(buf)
		if err == nil {
			return buf[:n], nil
		}
		var late net.Error
		if !errors.As(err, &late) || !late.Timeout() {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
}
