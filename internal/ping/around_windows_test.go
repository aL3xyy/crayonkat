package ping

import (
	"net"
	"net/netip"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// The number must reach Windows in the right byte order, or the check leaves by
// another adapter without an error.
func TestAroundPicksTheAdapter(t *testing.T) {
	card, err := net.InterfaceByName("Loopback Pseudo-Interface 1")
	if err != nil {
		t.Skip("no loopback adapter by that name:", err)
	}
	intoFusion = func(netip.Addr) bool { return true }
	defer func() { intoFusion = leadsToFusion }()
	Via(netip.MustParseAddr("127.0.0.1"), uint32(card.Index))
	defer Via(netip.Addr{}, 0)

	got := 0
	lc := net.ListenConfig{Control: func(network, _ string, c syscall.RawConn) error {
		if err := Around(network, "1.1.1.1:443", c); err != nil {
			return err
		}
		return c.Control(func(fd uintptr) {
			got, err = windows.GetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, 31)
		})
	}}
	l, listenErr := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if listenErr != nil || err != nil {
		t.Fatal(listenErr, err)
	}
	l.Close()
	// Windows gives it back in the usual order.
	if want := card.Index; got != want {
		t.Errorf("adapter %#x, want %#x", got, want)
	}
}

// Without Net Fusion, no address leads into its adapter.
func TestLeadsToFusion(t *testing.T) {
	for _, a := range []string{"1.1.1.1", "127.0.0.1", "2606:4700:4700::1111"} {
		if _, err := net.InterfaceByName(FusionAdapter); err == nil {
			t.Skip("Net Fusion is on")
		}
		if leadsToFusion(netip.MustParseAddr(a)) {
			t.Error(a)
		}
	}
}
