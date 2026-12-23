package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func question(t *testing.T, edns uint16) []byte {
	t.Helper()
	m := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 7, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("example.com."), Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}},
	}
	if edns > 0 {
		var h dnsmessage.ResourceHeader
		if err := h.SetEDNS0(int(edns), dnsmessage.RCodeSuccess, false); err != nil {
			t.Fatal(err)
		}
		m.Additionals = []dnsmessage.Resource{{Header: h, Body: &dnsmessage.OPTResource{}}}
	}
	b, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// long answers with about 1000 bytes.
func long(_ context.Context, query []byte) ([]byte, error) {
	var m dnsmessage.Message
	if err := m.Unpack(query); err != nil {
		return nil, err
	}
	m.Response, m.Additionals = true, nil
	for range 4 {
		m.Answers = append(m.Answers, dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET},
			Body:   &dnsmessage.TXTResource{TXT: []string{string(make([]byte, 230))}},
		})
	}
	return m.Pack()
}

func startResolver(t *testing.T, ask func(context.Context, []byte) ([]byte, error)) string {
	t.Helper()
	// It needs the same port for TCP and UDP. Windows can keep a block of 100
	// UDP ports for itself and gives out TCP ports in a row, so a port that's
	// free for TCP can be taken for UDP, and the next ones too. The other way
	// round it's free for UDP from the start.
	var r *resolver
	var err error
	for range 20 {
		var free net.PacketConn
		if free, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
			continue
		}
		addr := free.LocalAddr().String()
		_ = free.Close()
		if r, err = newResolver(addr, ask); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r.addr()
}

func askUDP(t *testing.T, addr string, query []byte) dnsmessage.Message {
	t.Helper()
	c, err := net.Dial("udp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(query); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64<<10)
	n, err := c.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	var m dnsmessage.Message
	if err := m.Unpack(buf[:n]); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestResolver(t *testing.T) {
	addr := startResolver(t, long)
	// Too long for plain UDP, so the PC asks again over TCP.
	if m := askUDP(t, addr, question(t, 0)); !m.Truncated || len(m.Answers) != 0 || m.ID != 7 || len(m.Questions) != 1 {
		t.Errorf("cut: %+v", m.Header)
	}
	if m := askUDP(t, addr, question(t, 4096)); m.Truncated || len(m.Answers) != 4 {
		t.Errorf("there was room: %+v", m.Header)
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	for range 2 { // One connection takes several.
		q := question(t, 0)
		if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
			t.Fatal(err)
		}
		var n [2]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, binary.BigEndian.Uint16(n[:]))
		if _, err := io.ReadFull(c, b); err != nil {
			t.Fatal(err)
		}
		var m dnsmessage.Message
		if err := m.Unpack(b); err != nil || len(m.Answers) != 4 {
			t.Errorf("over TCP: %v, %d answers", err, len(m.Answers))
		}
	}
}

// Without an answer Windows would wait and try again. "Failed" is faster.
func TestResolverFails(t *testing.T) {
	addr := startResolver(t, func(context.Context, []byte) ([]byte, error) { return nil, errors.New("no way") })
	if m := askUDP(t, addr, question(t, 0)); m.RCode != dnsmessage.RCodeServerFailure || !m.Response || m.ID != 7 {
		t.Errorf("%+v", m.Header)
	}
}
