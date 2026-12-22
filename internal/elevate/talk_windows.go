package elevate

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
	"strings"
	"sync"
	"time"
)

// hello is the first line of a helper. It shows it's the right one.
type hello struct {
	Token string `json:"token"`
}

// Helper is a copy of CrayonKat with admin rights that keeps running and takes
// orders, a line of JSON each.
type Helper struct {
	line
	ended chan struct{}
}

// Start opens a port only this machine can reach, starts the helper with admin
// rights and waits until it calls. Each line it sends goes to heard, and gone
// runs when it ended.
func Start(ctx context.Context, flag string, heard func([]byte), gone func()) (*Helper, error) {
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
	if err := Run(exe, flag+" "+ln.Addr().String()+"/"+token); err != nil {
		return nil, err
	}
	_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Second))
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return nil, fmt.Errorf("the helper didn't answer: %w", err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		lines := bufio.NewScanner(conn)
		var first hello
		if !lines.Scan() || json.Unmarshal(lines.Bytes(), &first) != nil || subtle.ConstantTimeCompare([]byte(first.Token), []byte(token)) != 1 {
			_ = conn.Close() // Some other program.
			continue
		}
		_ = conn.SetReadDeadline(time.Time{})
		h := &Helper{line: line{conn: conn}, ended: make(chan struct{})}
		go func() {
			for lines.Scan() {
				heard(lines.Bytes())
			}
			_ = conn.Close()
			close(h.ended)
			gone()
		}()
		return h, nil
	}
}

// Close sends the last order and lets the helper put everything back. If it
// hangs, closing the connection is the last thing that can be done from here.
func (h *Helper) Close(last any) {
	_ = h.Send(last)
	select {
	case <-h.ended:
	case <-time.After(8 * time.Second):
	}
	_ = h.conn.Close()
	<-h.ended
}

// Parent is the CrayonKat that started this helper.
type Parent struct{ line }

// Answer calls the CrayonKat that started this copy. where is its address and
// the token.
func Answer(where string) (*Parent, error) {
	addr, token, ok := strings.Cut(where, "/")
	to, err := netip.ParseAddrPort(addr)
	if !ok || err != nil || !to.Addr().IsLoopback() {
		return nil, errors.New("this is only for CrayonKat itself")
	}
	conn, err := net.Dial("tcp4", to.String())
	if err != nil {
		return nil, err
	}
	p := &Parent{line{conn: conn}}
	if err := p.Send(hello{token}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return p, nil
}

// Close ends the connection.
func (p *Parent) Close() { _ = p.conn.Close() }

// Orders are the lines that come in. It's closed when CrayonKat is gone.
func (p *Parent) Orders() <-chan []byte {
	orders := make(chan []byte)
	go func() {
		defer close(orders)
		lines := bufio.NewScanner(p.conn)
		for lines.Scan() {
			orders <- []byte(lines.Text()) // A copy: the scanner uses its own again.
		}
	}()
	return orders
}

type line struct {
	mu   sync.Mutex // For writing.
	conn net.Conn
}

// Send writes v as a line of JSON.
func (l *line) Send(v any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return json.NewEncoder(l.conn).Encode(v)
}
