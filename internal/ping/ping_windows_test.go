package ping

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func newPinger(t *testing.T) *Pinger {
	t.Helper()
	p, err := New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestPingThisMachine(t *testing.T) {
	p := newPinger(t)
	for range 3 { // The same handle works again and again.
		r, err := p.Ping(netip.MustParseAddr("127.0.0.1"), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if r.RTT <= 0 || r.RTT > 500*time.Millisecond {
			t.Errorf("RTT = %v", r.RTT)
		}
		if r.TTL == 0 {
			t.Error("no TTL")
		}
	}
}

func TestPingNobody(t *testing.T) {
	p := newPinger(t)
	tests := []struct {
		name, addr string
		want       error
	}{
		// 192.0.2.0/24 is set aside for documentation, nobody has it. Without
		// a network Windows says so, and that's right as well.
		{"nobody there", "192.0.2.1", ErrNoAnswer},
		{"no way there", "240.0.0.1", ErrNoNetwork},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := p.Ping(netip.MustParseAddr(tt.addr), 50*time.Millisecond)
			if !errors.Is(err, tt.want) && !errors.Is(err, ErrNoNetwork) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPingRouter(t *testing.T) {
	p := newPinger(t)
	here := netip.MustParseAddr("127.0.0.1")
	// There's no router before this machine itself.
	if r, err := p.PingRouter(here, 1, time.Second); err != nil || r.From != here {
		t.Errorf("reply = %+v, %v", r, err)
	}
}

func TestPingOnlyIPv4(t *testing.T) {
	p := newPinger(t)
	for _, addr := range []netip.Addr{{}, netip.MustParseAddr("::1")} {
		if _, err := p.Ping(addr, time.Second); err == nil || errors.Is(err, ErrNoAnswer) {
			t.Errorf("Ping(%v) = %v, want an error that isn't a lost ping", addr, err)
		}
	}
	// The same address, written the IPv6 way.
	if _, err := p.Ping(netip.MustParseAddr("::ffff:127.0.0.1"), time.Second); err != nil {
		t.Error(err)
	}
}

func TestRoundTrip(t *testing.T) {
	ms := func(f float64) time.Duration { return time.Duration(f * float64(time.Millisecond)) }
	tests := []struct {
		name          string
		ours, windows float64
		want          float64
	}{
		{"ours is finer", 24.8, 24, 24.8},
		{"under a millisecond", 0.4, 0, 0.4},
		{"we had to wait for the processor", 27.3, 24, 25},
		{"a slow router and a busy computer", 9, 0, 1},
		{"Windows rounded up", 24.6, 25, 24.6},
	}
	for _, tt := range tests {
		if got := roundTrip(ms(tt.ours), ms(tt.windows)); got != ms(tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, ms(tt.want))
		}
	}
}

// A mistake of ours that counts as a lost ping would look like a bad
// connection.
func TestFailure(t *testing.T) {
	tests := []struct {
		name string
		code windows.Errno
		want error
	}{
		{"timed out", 11010, ErrNoAnswer},
		{"a router says it can't be reached", 11003, ErrNoAnswer},
		{"too many routers on the way", 11013, ErrNoAnswer},
		{"general failure", 11050, ErrNoNetwork},
		{"no way to that network", windows.ERROR_NETWORK_UNREACHABLE, ErrNoNetwork},
		{"closed handle", windows.ERROR_INVALID_HANDLE, windows.ERROR_INVALID_HANDLE},
		{"wrong argument", windows.ERROR_INVALID_PARAMETER, windows.ERROR_INVALID_PARAMETER},
		{"just past the ping codes", 11051, windows.Errno(11051)},
	}
	for _, tt := range tests {
		if got := failure(tt.code); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}
