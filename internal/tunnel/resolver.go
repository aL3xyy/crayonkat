package tunnel

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	dnsWithin = 5 * time.Second
	dnsAtOnce = 256 // Questions at the same time. More have to ask again.
	dnsTCPs   = 32
	dnsIdle   = 10 * time.Second
)

// resolver is a DNS server on this PC that passes every question on, encrypted.
type resolver struct {
	udp    net.PacketConn
	tcp    net.Listener
	ask    func(context.Context, []byte) ([]byte, error)
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func newResolver(addr string, ask func(context.Context, []byte) ([]byte, error)) (*resolver, error) {
	tcp, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	udp, err := net.ListenPacket("udp", tcp.Addr().String())
	if err != nil {
		_ = tcp.Close()
		return nil, err
	}
	r := &resolver{udp: udp, tcp: tcp, ask: ask}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.wg.Go(r.serveUDP)
	r.wg.Go(r.serveTCP)
	return r, nil
}

func (r *resolver) addr() string { return r.tcp.Addr().String() }

func (r *resolver) Close() {
	r.cancel()
	_ = r.udp.Close()
	_ = r.tcp.Close()
	r.wg.Wait()
}

func (r *resolver) serveUDP() {
	slots := make(chan struct{}, dnsAtOnce)
	buf := make([]byte, 64<<10)
	for {
		n, from, err := r.udp.ReadFrom(buf)
		if r.ctx.Err() != nil {
			return
		}
		if err != nil {
			// Windows also reports here that an earlier answer didn't arrive.
			time.Sleep(10 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			continue
		}
		query := bytes.Clone(buf[:n])
		r.wg.Go(func() {
			defer func() { <-slots }()
			if reply := r.answer(query); reply != nil {
				_, _ = r.udp.WriteTo(fit(query, reply), from)
			}
		})
	}
}

func (r *resolver) serveTCP() {
	slots := make(chan struct{}, dnsTCPs)
	for {
		c, err := r.tcp.Accept()
		if r.ctx.Err() != nil {
			return
		}
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		r.wg.Go(func() {
			defer func() { <-slots }()
			defer c.Close()
			stop := context.AfterFunc(r.ctx, func() { _ = c.Close() })
			defer stop()
			for {
				_ = c.SetDeadline(time.Now().Add(dnsIdle))
				query, err := readMessage(c)
				if err != nil {
					return
				}
				reply := r.answer(query)
				if reply == nil || writeMessage(c, reply) != nil {
					return
				}
			}
		})
	}
}

// answer is nil for something that's no question.
func (r *resolver) answer(query []byte) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil || h.Response {
		return nil
	}
	ctx, cancel := context.WithTimeout(r.ctx, dnsWithin)
	defer cancel()
	reply, err := r.ask(ctx, query)
	if err == nil && len(reply) >= 12 {
		copy(reply, query[:2]) // The number of the question.
		return reply
	}
	return short(query, func(h *dnsmessage.Header) { h.RCode = dnsmessage.RCodeServerFailure })
}

// fit cuts an answer that's too long for UDP. The PC then asks over TCP.
func fit(query, reply []byte) []byte {
	most := 512
	var m dnsmessage.Message
	if m.Unpack(query) == nil {
		for _, a := range m.Additionals {
			if a.Header.Type == dnsmessage.TypeOPT {
				most = max(most, int(a.Header.Class)) // How much the PC takes.
			}
		}
	}
	if len(reply) <= most {
		return reply
	}
	return short(query, func(h *dnsmessage.Header) { h.Truncated = true })
}

// short is an answer to a question with nothing in it.
func short(query []byte, change func(*dnsmessage.Header)) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil {
		return nil
	}
	questions, err := p.AllQuestions()
	if err != nil {
		return nil
	}
	h.Response, h.RecursionAvailable = true, true
	change(&h)
	reply, err := (&dnsmessage.Message{Header: h, Questions: questions}).Pack()
	if err != nil {
		return nil
	}
	return reply
}

// readMessage and writeMessage are DNS over TCP: each message comes after its
// length.
func readMessage(r io.Reader) ([]byte, error) {
	var n [2]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(n[:]))
	_, err := io.ReadFull(r, b)
	return b, err
}

func writeMessage(w io.Writer, b []byte) error {
	if len(b) > 1<<16-1 {
		return errors.New("too long for DNS")
	}
	_, err := w.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
	return err
}

// cloudflareDNS are its addresses, the second one for when the first fails.
var cloudflareDNS = []string{"1.1.1.1", "1.0.0.1"}
