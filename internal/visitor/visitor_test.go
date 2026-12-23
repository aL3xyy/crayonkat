package visitor

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestTheirs(t *testing.T) {
	broken := errors.New("no list")
	const me, them, atBoot = 1, 2, 0 // Desktops. The last one is the background.
	tests := []struct {
		name string
		sys  fake
		want bool // It's someone else.
	}{
		{"my browser", fake{pid: 10, who: mine, desktop: me}, false},
		{"mine, but in the background", fake{pid: 10, who: mine, desktop: atBoot}, false},
		{"my browser as administrator", fake{pid: 10, who: hidden, desktop: me}, false},
		{"CrayonKat was started with the password of an administrator", fake{pid: 10, who: other, desktop: me}, false},
		{"the core of Windows", fake{pid: 4, who: kernel, desktop: atBoot}, false},
		{"antivirus", fake{pid: 10, who: hidden, desktop: atBoot, service: true}, false},
		{"antivirus, not hidden", fake{pid: 10, who: builtIn, desktop: atBoot}, false},
		// BITS downloads a page for every account that asks.
		{"a part of Windows", fake{pid: 10, who: builtIn, desktop: atBoot, service: true, windows: true}, true},
		{"a part of Windows, hidden", fake{pid: 10, who: hidden, desktop: atBoot, service: true, windows: true}, true},
		{"another account", fake{pid: 10, who: other, desktop: them}, true},
		{"another account, hidden", fake{pid: 10, who: hidden, desktop: them}, true},
		{"what they left in the background", fake{pid: 10, who: hidden, desktop: atBoot}, true},
		// Windows starts a few services for each account.
		{"a service on their desktop", fake{pid: 10, who: hidden, desktop: them, service: true}, true},
		// Or they could send something and end before anyone looks.
		{"gone already", fake{}, true},
		{"ended in between", fake{pid: 10, who: hidden, desktop: -1}, true},
		// Nobody gets locked out of their own dashboard over this.
		{"no list of connections", fake{connErr: broken}, false},
		{"no list of processes", fake{pid: 10, who: hidden, deskErr: broken}, false},
		{"no path of the program", fake{pid: 10, who: hidden, desktop: atBoot, winErr: broken}, false},
		{"no list of services", fake{pid: 10, who: hidden, desktop: atBoot, svcErr: broken}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := theirs(tt.sys, me, netip.AddrPort{}, netip.AddrPort{})
			if got != tt.want {
				t.Errorf("theirs = %v, want %v", got, tt.want)
			}
			if failed := tt.sys.connErr != nil || tt.sys.deskErr != nil || tt.sys.svcErr != nil || tt.sys.winErr != nil; (err != nil) != failed {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// Windows gives the number of a program that quit to a new one. Someone could
// connect, hand the connection on, quit, and wait until a program of mine has
// the number. So it can't wait for the first request.
func TestAsksRightAway(t *testing.T) {
	asked := make(chan bool, 2)
	ask := func(_, _ netip.AddrPort) (bool, error) { asked <- true; return true, nil }

	ctx := remember(t.Context(), conn{from: "127.0.0.1"}, ask)
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Error("nobody asked before the first request")
	}
	for range 2 {
		if !IsOther(ctx) {
			t.Error("IsOther = false, want the answer from then")
		}
	}
	if len(asked) > 0 {
		t.Error("asked twice")
	}

	// From another machine the dashboard is closed anyway.
	if IsOther(remember(t.Context(), conn{from: "192.0.2.7"}, ask)) || len(asked) > 0 {
		t.Error("asked about a visitor from another machine")
	}
}

// While CrayonKat starts, nobody serves the page yet, but people can connect.
func TestListenAsksBeforeServing(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan bool, 2)
	ln := listenAsk(inner, func(_, _ netip.AddrPort) (bool, error) { asked <- true; return true, nil })
	for range 2 {
		c, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	for range 2 {
		select {
		case <-asked:
		case <-time.After(2 * time.Second):
			t.Fatal("nobody asked before the page is served")
		}
	}
	for range 2 {
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		if !IsOther(Remember(t.Context(), c)) {
			t.Error("forgot the answer")
		}
		c.Close()
	}
	if len(asked) > 0 {
		t.Error("asked again")
	}
	ln.Close()
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}

type conn struct {
	net.Conn
	from string
}

func (c conn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(c.from), Port: 50000} }
func (conn) LocalAddr() net.Addr    { return &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080} }

type fake struct {
	pid                      uint32
	who                      account
	desktop                  int // -1 when it isn't there anymore.
	service                  bool
	connErr, deskErr, svcErr error
	windows                  bool
	winErr                   error
}

func (f fake) process(_, _ netip.AddrPort) (uint32, error) { return f.pid, f.connErr }
func (f fake) account(uint32) account                      { return f.who }
func (f fake) isWindows(uint32) (bool, error)              { return f.windows, f.winErr }
func (f fake) isService(uint32) (bool, error)              { return f.service, f.svcErr }
func (f fake) desktopOf(uint32) (uint32, bool, error) {
	return uint32(max(f.desktop, 0)), f.desktop >= 0, f.deskErr
}

// The test's own connection is always its own, on every system.
func TestConnection(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0"} {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Logf("no %s here: %v", addr, err)
			continue
		}
		defer ln.Close()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		in, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		if IsOther(Remember(context.Background(), in)) {
			t.Errorf("%s: took the test for someone else", addr)
		}
	}
	if IsOther(context.Background()) {
		t.Error("nothing is known, so nobody should be refused")
	}
}
