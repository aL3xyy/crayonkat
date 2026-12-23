package tunnel

import (
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// When the tunnel can't take IPv6, it must not go out next to it. This one asks
// the real Windows firewall, with an example address that only this PC has.
func TestBlockIPv6(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs admin rights, CI has them")
	}
	loop, err := winipcfg.LUIDFromIndex(1) // Always the loopback adapter.
	if err != nil {
		t.Fatal(err)
	}
	out := netip.MustParsePrefix("2001:db8:7::7/128")
	if err := loop.AddIPAddress(out); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loop.DeleteIPAddress(out) })
	listen := func(addr string) string {
		t.Helper()
		var ln net.Listener
		var err error
		for range 50 { // Windows checks a new address first.
			if ln, err = net.Listen("tcp", net.JoinHostPort(addr, "0")); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		return ln.Addr().String()
	}
	internet, here6, here4 := listen(out.Addr().String()), listen("::1"), listen("127.0.0.1")
	dial := func(addr string) error {
		c, err := net.DialTimeout("tcp", addr, 3*time.Second)
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	// Like someone on the internet who connects to a program on this PC. Going out
	// to ::1 is allowed, so it's the way in that has to stop this.
	fromOutside := func() error {
		d := net.Dialer{Timeout: 3 * time.Second, LocalAddr: &net.TCPAddr{IP: out.Addr().AsSlice()}}
		c, err := d.Dial("tcp", here6)
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	if err := errors.Join(dial(internet), fromOutside()); err != nil {
		t.Fatalf("before: %v", err)
	}
	w := &wholePC{}
	if err := w.blockIPv6(); err != nil {
		t.Fatal(err)
	}
	if err := dial(internet); !errors.Is(err, windows.WSAEACCES) {
		t.Errorf("IPv6 went out next to the tunnel: %v", err)
	}
	if fromOutside() == nil {
		t.Error("IPv6 came in next to the tunnel, and the answers go out the same way")
	}
	for _, addr := range []string{here6, here4} {
		if err := dial(addr); err != nil {
			t.Errorf("%s: %v, want this PC to reach itself", addr, err)
		}
	}
	w.openIPv6()
	if err := errors.Join(dial(internet), fromOutside()); err != nil {
		t.Errorf("after: %v", err)
	}
}
