package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/ping"
	"github.com/aL3xyy/crayonkat/internal/wintun"
)

// adapterName is what Windows calls the tunnel. The Connection page finds it by
// that.
const adapterName = "CrayonKat WARP"

// RunHelper is the copy of CrayonKat with admin rights. where is the address and
// the token of the one that started it. It returns when that one says so, or is
// gone, and then Windows removes the adapter with its routes and the DNS rule.
func RunHelper(where string) error {
	parent, err := elevate.Answer(where)
	if err != nil {
		return err
	}
	defer parent.Close()
	// Making the connection takes a while. It ends early if CrayonKat does.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	orders := make(chan order)
	go func() {
		defer close(orders)
		defer cancel()
		for line := range parent.Orders() {
			var o order
			if json.Unmarshal(line, &o) != nil {
				continue
			}
			if o.Quit {
				return
			}
			select {
			case orders <- o:
			case <-ctx.Done():
				return
			}
		}
	}()
	var w *wholePC
	defer func() {
		if w != nil {
			w.Close()
		}
	}()
	for o := range orders {
		if w == nil {
			w, err = start(ctx, o, func(quiet bool) { _ = parent.Send(report{Quiet: quiet}) })
		} else {
			err = w.setDNS(o.Mode)
		}
		if err != nil {
			_ = parent.Send(report{Err: err.Error(), NoAnswer: errors.Is(err, errNoAnswer)})
			return err
		}
		if err := parent.Send(report{Mode: o.Mode}); err != nil {
			return err
		}
	}
	return nil
}

// wholePC is the tunnel for everything on this PC.
type wholePC struct {
	luid   winipcfg.LUID
	engine *engine
	own    netip.Addr // This PC's address in the tunnel.
	stop   context.CancelFunc
	wg     sync.WaitGroup

	dns  *resolver
	rule *wf.Session
	six  *wf.Session // Keeps IPv6 in, if the tunnel can't take it.
}

func start(ctx context.Context, o order, quiet func(bool)) (*wholePC, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("the helper has no admin rights")
	}
	if err := o.Account.check(); err != nil {
		return nil, err
	}
	if !o.Server.Is4() || !o.Server.IsGlobalUnicast() || o.Server.IsPrivate() {
		return nil, errors.New("not a server for the tunnel")
	}
	if _, err := wintun.Load(); err != nil {
		return nil, fmt.Errorf("set up the network driver: %w", err)
	}
	// Always the same ones, or Windows would think of a new network every time.
	id, err := windows.GUIDFromString("{4c0a7f1e-93d2-4b58-a6e4-1d7b52c98e30}")
	if err != nil {
		return nil, err
	}
	tun.WintunTunnelType, tun.WintunStaticRequestedGUID = adapterName, &id
	t, err := tun.CreateTUN(adapterName, mtu)
	if err != nil {
		return nil, fmt.Errorf("windows couldn't make the network adapter, a restart of the PC often helps: %w", err)
	}
	w := &wholePC{luid: winipcfg.LUID(t.(*tun.NativeTun).LUID()), own: netip.MustParseAddr(o.Account.V4)}
	// Before any route: if Cloudflare doesn't answer, nothing has changed.
	if w.engine, err = connect(ctx, t, o.Account, o.Server, pinBelow); err != nil {
		return nil, err
	}
	if err := w.setUp(o); err != nil {
		w.Close()
		return nil, err
	}
	ticking, stop := context.WithCancel(context.Background())
	w.stop = stop
	w.wg.Go(func() { w.engine.watch(ticking, func() { quiet(w.engine.quiet.Load()) }) })
	return w, nil
}

// pinBelow makes the tunnel itself leave by the real network adapter. It runs
// again all the time, because that can be another one after the WiFi is gone.
func pinBelow(b conn.Bind) {
	_, index, err := ping.OwnAddress(netip.AddrFrom4([4]byte{1, 1, 1, 1}))
	if err != nil {
		return // No network. The old one may come back.
	}
	if s, ok := b.(conn.BindSocketToInterface); ok {
		_ = s.BindSocketToInterface4(index, false)
	}
}

func (w *wholePC) setUp(o order) error {
	six := netip.MustParseAddr(o.Account.V6)
	if err := w.addresses(windows.AF_INET, netip.PrefixFrom(w.own, 32)); err != nil {
		return fmt.Errorf("give the tunnel its address: %w", err)
	}
	// Usually that's because IPv6 is off in Windows, and then the block does
	// nothing. In case it's something else, IPv6 must not go out next to the
	// tunnel without anyone noticing. Sites with IPv4 too open over that.
	has6 := w.addresses(windows.AF_INET6, netip.PrefixFrom(six, 128)) == nil
	if !has6 {
		err := w.blockIPv6()
		// With the Windows filter service off, there's no block. That only matters
		// if IPv6 has a way out.
		if _, no := ping.WayOut6(); err != nil && no == nil {
			return fmt.Errorf("keep IPv6 from going out next to the tunnel: %w", err)
		}
	}
	if err := w.setDNS(o.Mode); err != nil {
		return err
	}
	// Two halves win over the normal way without touching it. What's in the home
	// network has a closer route and stays there.
	if err := w.routes(windows.AF_INET, w.own, "0.0.0.0/1", "128.0.0.0/1"); err != nil {
		return fmt.Errorf("send the traffic through the tunnel: %w", err)
	}
	if !has6 {
		return nil
	}
	if err := w.routes(windows.AF_INET6, six, "::/1", "8000::/1"); err != nil {
		return fmt.Errorf("send the IPv6 traffic through the tunnel: %w", err)
	}
	return nil
}

func (w *wholePC) addresses(family winipcfg.AddressFamily, own netip.Prefix) error {
	if err := w.luid.SetIPAddressesForFamily(family, []netip.Prefix{own}); err != nil {
		return err
	}
	row, err := w.luid.IPInterface(family)
	if err != nil {
		return err
	}
	row.RouterDiscoveryBehavior = winipcfg.RouterDiscoveryDisabled
	row.DadTransmits = 0 // Nobody else has the address, so it's ready at once.
	row.ManagedAddressConfigurationSupported, row.OtherStatefulConfigurationSupported = false, false
	row.NLMTU = mtu
	row.UseAutomaticMetric, row.Metric = false, 0 // Its DNS is asked first.
	return row.Set()
}

// routes replaces the ones Windows made for the adapter, except the one to its own
// address: without that, nobody reaches our DNS server there. The others, like
// 224.0.0.0/4, would pull a search for a printer at home into the tunnel.
func (w *wholePC) routes(family winipcfg.AddressFamily, own netip.Addr, to ...string) error {
	rows, err := winipcfg.GetIPForwardTable2(family)
	if err != nil {
		return err
	}
	for i := range rows {
		if rows[i].InterfaceLUID != w.luid || rows[i].DestinationPrefix.Prefix() == netip.PrefixFrom(own, own.BitLen()) {
			continue
		}
		if err := rows[i].Delete(); err != nil && !errors.Is(err, windows.ERROR_NOT_FOUND) {
			return err
		}
	}
	hop := netip.IPv4Unspecified()
	if family == windows.AF_INET6 {
		hop = netip.IPv6Unspecified()
	}
	for _, s := range to {
		if err := w.luid.AddRoute(netip.MustParsePrefix(s), hop, 0); err != nil {
			return err
		}
	}
	return nil
}

// setDNS is all that differs between the modes. The rule stays while it changes:
// a name may have to be asked for twice, but never outside the tunnel.
func (w *wholePC) setDNS(m Mode) error {
	if m == TrafficOnly {
		err := w.luid.FlushDNS(windows.AF_INET)
		w.closeDNS()
		return err
	}
	w.closeResolver()
	servers := []netip.Addr{netip.MustParseAddr(cloudflareDNS[0]), netip.MustParseAddr(cloudflareDNS[1])}
	var ask func(context.Context, []byte) ([]byte, error)
	switch m {
	case AllUDP:
	case AllTLS:
		ask = overTLS()
	case AllHTTPS:
		ask = overHTTPS()
	default:
		return errNoMode
	}
	if ask != nil {
		var err error
		// The address is new, and Windows may need a moment for it.
		for until := time.Now().Add(3 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if w.dns, err = newResolver(net.JoinHostPort(w.own.String(), "53"), ask); err == nil {
				break
			}
			if time.Now().After(until) {
				return fmt.Errorf("start the encrypted DNS: %w", err)
			}
		}
		servers = []netip.Addr{w.own}
	}
	if err := w.luid.SetDNS(windows.AF_INET, servers, nil); err != nil {
		return fmt.Errorf("set the DNS of the tunnel: %w", err)
	}
	if w.rule != nil {
		return nil
	}
	if err := w.onlyOurDNS(); err != nil {
		return fmt.Errorf("keep the DNS in the tunnel: %w", err)
	}
	return nil
}

// onlyOurDNS blocks DNS outside the tunnel. Windows asks the servers of every
// adapter at once, so the router's would still see each name. The rule is gone
// with this program, however it ends.
func (w *wholePC) onlyOurDNS() error {
	s, rule, err := newRules("DNS", "Keeps DNS in the tunnel")
	if err != nil {
		return err
	}
	w.rule = s
	dns := &wf.Match{Field: wf.FieldIPRemotePort, Op: wf.MatchTypeEqual, Value: uint16(53)}
	add := func(name string, at wf.LayerID, weight uint64, do wf.Action, more ...*wf.Match) error {
		return rule(name, at, weight, do, append([]*wf.Match{dns}, more...)...)
	}
	inside := &wf.Match{Field: wf.FieldIPLocalInterface, Op: wf.MatchTypeEqual, Value: uint64(w.luid)}
	four, six := wf.LayerALEAuthConnectV4, wf.LayerALEAuthConnectV6
	return errors.Join(
		add("DNS in the tunnel", four, 10, wf.ActionPermit, inside),
		add("DNS in the tunnel", six, 10, wf.ActionPermit, inside),
		add("DNS on this PC", four, 10, wf.ActionPermit, to("127.0.0.0/8")),
		add("DNS on this PC", six, 10, wf.ActionPermit, to("::1/128")),
		add("DNS of the tunnel", four, 10, wf.ActionPermit, to(w.own.String()+"/32")),
		add("other DNS", four, 1, wf.ActionBlock),
		add("other DNS", six, 1, wf.ActionBlock),
	)
}

type addRule func(name string, at wf.LayerID, weight uint64, do wf.Action, when ...*wf.Match) error

// newRules starts a set of firewall rules. Closing the session removes them, and
// so does the end of this program.
func newRules(name, about string) (*wf.Session, addRule, error) {
	s, err := wf.New(&wf.Options{Name: "CrayonKat", Description: about, Dynamic: true})
	if err != nil {
		return nil, nil, err
	}
	guid, err := windows.GenerateGUID()
	if err == nil {
		err = s.AddSublayer(&wf.Sublayer{ID: wf.SublayerID(guid), Name: "CrayonKat " + name, Weight: math.MaxUint16})
	}
	if err != nil {
		_ = s.Close()
		return nil, nil, err
	}
	return s, func(name string, at wf.LayerID, weight uint64, do wf.Action, when ...*wf.Match) error {
		id, err := windows.GenerateGUID()
		if err != nil {
			return err
		}
		return s.AddRule(&wf.Rule{ID: wf.RuleID(id), Name: "CrayonKat: " + name, Layer: at, Sublayer: wf.SublayerID(guid), Weight: weight, Conditions: when, Action: do})
	}, nil
}

func to(prefix string) *wf.Match {
	return &wf.Match{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypePrefix, Value: netip.MustParsePrefix(prefix)}
}

// blockIPv6 only leaves the IPv6 that never goes to the internet.
func (w *wholePC) blockIPv6() error {
	s, add, err := newRules("IPv6", "Keeps IPv6 from going out next to the tunnel")
	if err != nil {
		return err
	}
	w.six = s
	var failed []error
	// The second one is for connections from outside. The answers to those would
	// go out next to the tunnel too.
	for _, at := range []wf.LayerID{wf.LayerALEAuthConnectV6, wf.LayerALEAuthRecvAcceptV6} {
		failed = append(failed,
			add("IPv6 on this PC", at, 10, wf.ActionPermit, to("::1/128")),
			add("IPv6 at home", at, 10, wf.ActionPermit, to("fe80::/10")),
			add("private IPv6", at, 10, wf.ActionPermit, to("fc00::/7")),
			add("IPv6 to everyone at home", at, 10, wf.ActionPermit, to("ff00::/8")),
			add("other IPv6", at, 1, wf.ActionBlock),
		)
	}
	return errors.Join(failed...)
}

func (w *wholePC) openIPv6() {
	if w.six != nil {
		_ = w.six.Close()
		w.six = nil
	}
}

func (w *wholePC) closeDNS() {
	if w.rule != nil {
		_ = w.rule.Close()
		w.rule = nil
	}
	w.closeResolver()
}

func (w *wholePC) closeResolver() {
	if w.dns != nil {
		w.dns.Close()
		w.dns = nil
	}
}

// Close gives the traffic back. The adapter takes its routes and DNS with it.
func (w *wholePC) Close() {
	if w.stop != nil {
		w.stop()
		w.wg.Wait()
	}
	w.closeDNS()
	w.engine.dev.Close()
	w.openIPv6()
}
