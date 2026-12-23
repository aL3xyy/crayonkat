package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

// Supported is true on Windows.
func Supported() bool { return true }

// New is a tunnel that's off. path is where the account is saved.
func New(ctx context.Context, path string) *Switch {
	return newSwitch(ctx, path, system{
		register: func(ctx context.Context) (account, error) { return registerAt(ctx, registerURL) },
		known:    func(ctx context.Context, a account) bool { return knownAt(ctx, registerURL, a) },
		all:      startAll,
		proxy:    startProxy,
		check:    func(ctx context.Context) error { return opens(ctx, nil) },
		vpn: func() bool {
			r, err := ping.RouteTo(netip.AddrFrom4([4]byte{1, 1, 1, 1}))
			return err == nil && r.Tunnel
		},
		only6: func() bool {
			_, ok := ping.OnlyIPv6()
			return ok
		},
	})
}

// order goes to the helper, a line of JSON.
type order struct {
	Mode    Mode       `json:"mode"`
	Account account    `json:"account"`
	Server  netip.Addr `json:"server"`
	Quit    bool       `json:"quit,omitempty"`
}

// report comes from it.
type report struct {
	Mode     Mode   `json:"mode"`  // The one that's on now, after an order.
	Quiet    bool   `json:"quiet"` // Cloudflare doesn't answer.
	Err      string `json:"err,omitempty"`
	NoAnswer bool   `json:"noAnswer,omitempty"` // Err is that Cloudflare didn't answer.
}

// orderWithin is longer than all ports together take, and making the adapter.
const orderWithin = 45 * time.Second

// allRun is the helper, while it runs.
type allRun struct {
	helper *elevate.Helper
	first  order
	gone   chan struct{} // Closed when it ended.
	heard  chan report   // Answers to an order.

	mu    sync.Mutex
	quiet bool
}

func startAll(ctx context.Context, a account, m Mode, end func(error)) (running, error) {
	a.Token, a.ID = "", "" // It doesn't need them.
	r := &allRun{first: order{Mode: m, Account: a, Server: findServer(ctx)}, heard: make(chan report, 1), gone: make(chan struct{})}
	h, err := elevate.Start(ctx, HelperFlag, r.take, func() { close(r.gone); end(nil) })
	if errors.Is(err, elevate.ErrDeclined) {
		return nil, ErrDeclined
	}
	if err != nil {
		return nil, err
	}
	r.helper = h
	if err := r.send(ctx, r.first); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *allRun) take(line []byte) {
	var rep report
	if json.Unmarshal(line, &rep) != nil {
		return
	}
	r.mu.Lock()
	r.quiet = rep.Quiet
	r.mu.Unlock()
	if rep.Mode != "" || rep.Err != "" {
		select {
		case r.heard <- rep:
		default:
		}
	}
}

// send gives an order and waits until it's done.
func (r *allRun) send(ctx context.Context, o order) error {
	select { // An answer that came too late for the last one.
	case <-r.heard:
	default:
	}
	if err := r.helper.Send(o); err != nil {
		return err
	}
	select {
	case rep := <-r.heard:
		switch {
		case rep.NoAnswer:
			return errNoAnswer
		case rep.Err != "":
			return errors.New(rep.Err)
		}
		return nil
	case <-r.gone:
		return errStopped
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(orderWithin):
		return errors.New("windows took too long to set up the connection")
	}
}

func (r *allRun) SetMode(m Mode) error {
	o := r.first
	o.Mode = m
	return r.send(context.Background(), o)
}

func (r *allRun) Quiet() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.quiet
}

func (r *allRun) Close() { r.helper.Close(order{Quit: true}) }
