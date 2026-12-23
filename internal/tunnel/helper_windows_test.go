package tunnel

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"github.com/aL3xyy/crayonkat/internal/wintun"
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

// With DNS over TLS or HTTPS, Windows asks CrayonKat on the tunnel's own address.
// That has to go on working once the traffic goes through the tunnel. The adapter
// and the addresses here are examples, so the PC's internet stays as it is.
func TestOwnAddressAnswersAfterRoutes(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs admin rights, CI has them")
	}
	if _, err := wintun.Load(); err != nil {
		t.Fatal(err)
	}
	dev, err := tun.CreateTUN("CrayonKat test", mtu)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dev.Close() })
	own4, own6 := netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("2001:db8:7::7")
	w := &wholePC{luid: winipcfg.LUID(dev.(*tun.NativeTun).LUID()), own: own4}
	for _, tt := range []struct {
		name   string
		family winipcfg.AddressFamily
		own    netip.Addr
		routes []string
		more   []string // Windows makes one to the last address of every IPv4 route.
	}{
		{"IPv4", windows.AF_INET, own4, []string{"192.0.2.0/25", "192.0.2.128/25"}, []string{"192.0.2.127/32", "192.0.2.255/32"}},
		{"IPv6", windows.AF_INET6, own6, []string{"2001:db8:7::/65", "2001:db8:7:0:8000::/65"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := w.addresses(tt.family, netip.PrefixFrom(tt.own, tt.own.BitLen())); err != nil {
				t.Fatal(err)
			}
			var r *resolver
			for range 50 { // Windows may need a moment for a new address.
				if r, err = newResolver(netip.AddrPortFrom(tt.own, 0).String(), func(_ context.Context, q []byte) ([]byte, error) { return q, nil }); err == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.Close)
			ask := func() error {
				c, err := net.Dial("udp", r.udp.LocalAddr().String())
				if err != nil {
					return err
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(time.Second))
				if _, err := c.Write(make([]byte, 12)); err != nil { // The shortest question there is.
					return err
				}
				_, err = c.Read(make([]byte, 512))
				return err
			}
			for range 5 {
				if err = ask(); err == nil {
					break
				}
			}
			if err != nil {
				t.Fatalf("no answer even before the routes: %v", err)
			}
			if err := w.routes(tt.family, tt.own, tt.routes...); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				if err := ask(); err != nil {
					t.Fatalf("no answer once the routes are there: %v", err)
				}
			}
			// Windows makes more for each adapter, like 224.0.0.0/4 for a search for a
			// printer. Those have to leave by the real adapter.
			want := []string{netip.PrefixFrom(tt.own, tt.own.BitLen()).String()}
			want = append(append(want, tt.routes...), tt.more...)
			rows, err := winipcfg.GetIPForwardTable2(tt.family)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for i := range rows {
				if rows[i].InterfaceLUID == w.luid {
					got = append(got, rows[i].DestinationPrefix.Prefix().String())
				}
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("routes = %v, want %v", got, want)
			}
		})
	}
}
