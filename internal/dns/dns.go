// Package dns switches which DNS servers this computer asks, and shows which
// ones answer the fastest.
package dns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/files"
)

// HelperFlag comes before the helper's one argument.
const HelperFlag = "-dns-helper"

// IDs of the choices that aren't a service.
const (
	Reset = "reset" // Back to what was there before CrayonKat changed it.
	Auto  = "auto"  // What the router hands out.
	Own   = "own"   // What someone had set by hand before.
)

var (
	// ErrDeclined means someone clicked No when Windows asked.
	ErrDeclined = errors.New("windows needs your OK to change the DNS. Pick it again and click Yes")
	ErrTunnel   = errors.New("your VPN picks the DNS while it's on. Turn it off to change it here")
	ErrBusy     = errors.New("windows is still asking about the last change")
	ErrUnknown  = errors.New("no such DNS")
	errNoAuto   = errors.New("this PC has a fixed IP address, so your router gives it no DNS")
	errNotTaken = errors.New("windows didn't take the new DNS. Try again")
)

// service is a public DNS anyone may use.
type service struct {
	id, name, about string
	v4, v6          []netip.Addr
}

var services = []service{
	{"cloudflare", "Cloudflare", "", addrs("1.1.1.1", "1.0.0.1"), addrs("2606:4700:4700::1111", "2606:4700:4700::1001")},
	{"google", "Google", "", addrs("8.8.8.8", "8.8.4.4"), addrs("2001:4860:4860::8888", "2001:4860:4860::8844")},
	{"quad9", "Quad9", "Blocks sites known to be harmful", addrs("9.9.9.9", "149.112.112.112"), addrs("2620:fe::fe", "2620:fe::9")},
}

func addrs(list ...string) []netip.Addr {
	out := make([]netip.Addr, len(list))
	for i, s := range list {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

// card is the network adapter the internet goes through. Windows keeps the DNS
// for each one, so switching it on the cable changes nothing for the WiFi.
type card struct {
	id, name string
	set      []netip.Addr // By hand, IPv4 first. Empty means automatic.
	given    []netip.Addr // What the router hands out.
	ipv6     bool         // It has IPv6, so that needs the same DNS too.
	fixed    bool         // Its IP address is set by hand, so a router gives it no DNS.
	locked   error        // Why its DNS can't be changed from here.
}

// system is what Windows does, or a fake one.
type system interface {
	card() (card, error)
	// ask sets the servers of an adapter with admin rights, none for automatic.
	// It returns once the user answered, which can be before it's done.
	ask(card string, servers []netip.Addr) error
}

// Choice is one DNS to pick.
type Choice struct {
	ID, Name, About string
	Addrs           []netip.Addr
	On              bool
	Timed           bool
	Time            time.Duration // Of one lookup. 0 if it didn't answer.
	Fastest         bool
}

// Status is what the page shows.
type Status struct {
	Card    string // What Windows calls the adapter.
	Choices []Choice
	Busy    bool   // Windows is asking, or it isn't done yet.
	Changed bool   // By CrayonKat, so Reset can put it back.
	Before  string // What the PC had, in words.
	Locked  error  // Why it can't be changed from here.
	Err     error
}

// change is what CrayonKat did to an adapter. It's saved, to go back after a
// restart too. No servers means automatic.
type change struct {
	Before []netip.Addr `json:"before"` // Before the first one.
	Was    []netip.Addr `json:"was"`    // Right before the latest one.
	Set    []netip.Addr `json:"set"`    // The latest one.
}

// left is true for servers this change can have left behind. It's written before
// Windows asks, and nobody may be there anymore to see how it ended. So it can
// be the old ones, the new ones, or the new ones for IPv4 only.
func (c change) left(set []netip.Addr) bool {
	return slices.Equal(set, c.Set) || slices.Equal(set, c.Was) || slices.Equal(set, slices.Concat(only4(c.Set), only6(c.Was)))
}

// Switch changes the DNS. Make one with New.
type Switch struct {
	sys    system
	lookUp func(ctx context.Context, server string) (time.Duration, error)
	path   string
	within time.Duration // How long Windows gets to take a change.

	mu    sync.Mutex
	busy  bool
	err   error
	saved map[string]change // By adapter. Never changed in place.
	times map[netip.Addr]time.Duration
}

func newSwitch(path string, sys system, lookUp func(context.Context, string) (time.Duration, error)) *Switch {
	s := &Switch{sys: sys, lookUp: lookUp, path: path, within: 10 * time.Second}
	if path == "" {
		return s
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &s.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.saved = nil
		slog.Warn("saved DNS unreadable", "file", path, "err", err)
	}
	return s
}

// Status reads the DNS from Windows every time, so a change made there shows
// up too.
func (s *Switch) Status() Status {
	c, err := s.sys.card()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Card: c.name, Busy: s.busy, Locked: c.locked, Err: s.err, Choices: s.choices(c)}
	if last, ok := s.last(c); ok {
		st.Changed, st.Before = true, words(c, last.Before)
	}
	if err != nil {
		st.Err, st.Choices = err, nil
	}
	return st
}

// last is what CrayonKat did to this adapter. It doesn't count anymore once
// someone changed it in the Windows settings. Needs s.mu.
func (s *Switch) last(c card) (change, bool) {
	last, ok := s.saved[c.id]
	if !ok || !last.left(c.set) || slices.Equal(last.Before, c.set) {
		return change{}, false
	}
	return last, true
}

// words says which DNS these servers are.
func words(c card, servers []netip.Addr) string {
	c.set = servers
	switch id := chosen(c); id {
	case Auto:
		if c.fixed {
			return "None"
		}
		return "Automatic"
	case Own:
		return servers[0].String()
	default:
		return services[slices.IndexFunc(services, func(v service) bool { return v.id == id })].name
	}
}

// choices are all DNS to pick on this adapter. Needs s.mu.
func (s *Switch) choices(c card) []Choice {
	now := chosen(c)
	var list []Choice
	switch {
	case !c.fixed:
		list = []Choice{{ID: Auto, Name: "Automatic", About: "The one your router gives you", Addrs: c.given}}
	case now == Auto:
		list = []Choice{{ID: Auto, Name: "None", About: "Nothing is set on this PC"}}
	}
	for _, v := range services {
		list = append(list, Choice{ID: v.id, Name: v.name, About: v.about, Addrs: v.v4})
	}
	if own := s.own(c); len(own) > 0 {
		list = append(list, Choice{ID: Own, Name: "Your own", About: "Set by hand before", Addrs: own})
	}
	for i := range list {
		list[i].On = list[i].ID == now
		if len(list[i].Addrs) > 0 {
			list[i].Time, list[i].Timed = s.times[list[i].Addrs[0]]
		}
	}
	markFastest(list)
	return list
}

// own are the servers someone had set by hand, none if there weren't any.
// Needs s.mu.
func (s *Switch) own(c card) []netip.Addr {
	if chosen(c) == Own {
		return c.set
	}
	was := c
	was.set = s.saved[c.id].Before
	if chosen(was) == Own {
		return was.set
	}
	return nil
}

// chosen is the ID of the DNS that's set on an adapter.
// A service set for only one of IPv4 and IPv6 counts as someone's own, so it can
// be picked to set the other one too.
func chosen(c card) string {
	if len(c.set) == 0 {
		return Auto
	}
	if len(only4(c.set)) == 0 || c.ipv6 && len(only6(c.set)) == 0 {
		return Own
	}
	for _, v := range services {
		if !slices.ContainsFunc(c.set, func(a netip.Addr) bool { return !slices.Contains(v.v4, a) && !slices.Contains(v.v6, a) }) {
			return v.id
		}
	}
	return Own
}

// clearly is how much faster the fastest one has to be. Less is luck.
const clearly = 3 * time.Millisecond

func markFastest(list []Choice) {
	best, second := -1, time.Duration(0)
	for i, c := range list {
		switch {
		case c.Time == 0:
		case best < 0:
			best = i
		case c.Time < list[best].Time:
			best, second = i, list[best].Time
		case second == 0 || c.Time < second:
			second = c.Time
		}
	}
	if best >= 0 && second-list[best].Time >= clearly {
		list[best].Fastest = true
	}
}

// Pick changes the DNS. It returns right away: Windows asks first, and Status
// tells when it's done, or why not.
func (s *Switch) Pick(id string) error {
	c, err := s.sys.card()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return ErrBusy
	}
	servers, err := s.servers(c, id)
	if err != nil {
		return err
	}
	if c.locked != nil {
		return c.locked
	}
	s.err = nil
	if id == chosen(c) || slices.Equal(servers, c.set) {
		return nil
	}
	last, ok := s.last(c)
	if !ok {
		last.Before = c.set
	}
	last.Was, last.Set = c.set, servers
	// Before the change: without it there'd be no way back.
	if err := s.keep(c.id, last); err != nil {
		return err
	}
	s.busy = true
	go func() {
		err := s.apply(c.id, servers)
		if err != nil {
			slog.Warn("change the DNS", "adapter", c.name, "to", id, "err", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.busy, s.err = false, err
	}()
	return nil
}

// servers are the addresses behind an ID, none for automatic. Needs s.mu.
func (s *Switch) servers(c card, id string) ([]netip.Addr, error) {
	switch id {
	case Auto:
		if c.fixed && len(c.set) > 0 {
			return nil, errNoAuto
		}
		return nil, nil
	case Own:
		if own := s.own(c); len(own) > 0 {
			return own, nil
		}
	case Reset:
		if last, ok := s.last(c); ok {
			return last.Before, nil
		}
		return c.set, nil // Nothing to go back to.
	}
	for _, v := range services {
		if v.id != id {
			continue
		}
		if c.ipv6 {
			return slices.Concat(v.v4, v.v6), nil
		}
		return v.v4, nil
	}
	return nil, ErrUnknown
}

// keep saves the change of one adapter, unless it can't be written. Needs s.mu.
func (s *Switch) keep(card string, last change) error {
	next := maps.Clone(s.saved)
	if next == nil {
		next = map[string]change{}
	}
	next[card] = last
	if s.path != "" {
		data, err := json.Marshal(next)
		if err == nil {
			err = files.Replace(s.path, data)
		}
		if err != nil {
			return fmt.Errorf("remember your old DNS: %w", err)
		}
	}
	s.saved = next
	return nil
}

// apply asks for it and waits until Windows has it. The helper can't say if it
// worked, so the setting itself is what counts.
func (s *Switch) apply(id string, servers []netip.Addr) error {
	err := s.sys.ask(id, servers)
	if errors.Is(err, elevate.ErrDeclined) {
		return ErrDeclined
	}
	if err != nil {
		return err
	}
	for until := time.Now().Add(s.within); time.Now().Before(until); time.Sleep(200 * time.Millisecond) {
		if c, err := s.sys.card(); err == nil && c.id == id && slices.Equal(c.set, servers) {
			return nil
		}
	}
	return errNotTaken
}

func only4(list []netip.Addr) []netip.Addr {
	return slices.DeleteFunc(slices.Clone(list), func(a netip.Addr) bool { return !a.Is4() })
}

func only6(list []netip.Addr) []netip.Addr {
	return slices.DeleteFunc(slices.Clone(list), netip.Addr.Is4)
}

// Compare looks up a few well known names with every DNS there is to pick.
func (s *Switch) Compare(ctx context.Context) error {
	c, err := s.sys.card()
	if err != nil {
		return err
	}
	if c.locked != nil {
		return c.locked
	}
	s.mu.Lock()
	list := s.choices(c)
	s.mu.Unlock()
	var mu sync.Mutex
	times := map[netip.Addr]time.Duration{}
	var wg sync.WaitGroup
	for _, one := range list {
		if len(one.Addrs) == 0 {
			continue
		}
		addr := one.Addrs[0]
		wg.Go(func() {
			took, _ := s.lookUp(ctx, netip.AddrPortFrom(addr, 53).String()) // 0 without an answer.
			mu.Lock()
			defer mu.Unlock()
			times[addr] = took
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.times = times
	return nil
}
