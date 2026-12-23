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
	"strings"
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
	ErrDeclined = errors.New("windows needs your permission to change the DNS. Choose it again and click Yes")
	ErrTunnel   = errors.New("your VPN controls the DNS while it's on. Turn off the VPN to change it here")
	ErrBusy     = errors.New("windows is still asking about the last change")
	ErrUnknown  = errors.New("no such DNS")
	errNoAuto   = errors.New("this PC has a fixed IP address, so it can't get a DNS server from your router")
	errOdd      = errors.New("CrayonKat couldn't restore your current DNS later, so it won't change it. Change it in the Windows settings")
	errNotTaken = errors.New("windows didn't accept the new DNS. Try again")
)

// service is a public DNS anyone may use.
type service struct {
	id, name, about string
	v4, v6          []netip.Addr
	https, tls      string // Its address for HTTPS and its name for TLS.
}

var services = []service{
	{"cloudflare", "Cloudflare", "", addrs("1.1.1.1", "1.0.0.1"), addrs("2606:4700:4700::1111", "2606:4700:4700::1001"), "https://cloudflare-dns.com/dns-query", "tls://one.one.one.one"},
	{"google", "Google", "", addrs("8.8.8.8", "8.8.4.4"), addrs("2001:4860:4860::8888", "2001:4860:4860::8844"), "https://dns.google/dns-query", "tls://dns.google"},
	{"quad9", "Quad9", "Blocks websites known to be harmful", addrs("9.9.9.9", "149.112.112.112"), addrs("2620:fe::fe", "2620:fe::9"), "https://dns.quad9.net/dns-query", "tls://dns.quad9.net"},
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
	set      []server     // By hand, IPv4 first. Empty means automatic.
	given    []netip.Addr // What the router hands out.
	ipv6     bool         // It has IPv6, so that needs the same DNS too.
	only6    bool         // The network has no IPv4, so only the IPv6 servers can be reached.
	fixed    bool         // Its IP address is set by hand, so a router gives it no DNS.
	locked   error        // Why its DNS can't be changed from here.
}

// system is what Windows does, or a fake one.
type system interface {
	card() (card, error)
	// ask sets the servers of an adapter with admin rights, none for automatic.
	// It returns once the user answered, which can be before it's done.
	// It also takes the ones in drop off the list for TLS.
	ask(card string, servers []server, drop []netip.Addr) error
	// listed is true if a server is on that list.
	listed(a netip.Addr) bool
	// askClear makes Windows forget the answers it remembers, with admin rights.
	// ask does that too.
	askClear() error
	// remember puts a test name among those answers. false if that didn't work.
	remember() bool
	// remembers is true while it's still there.
	remembers() bool
}

// Choice is one DNS to pick.
type Choice struct {
	ID, Name, About string
	Addrs           []netip.Addr
	On              bool
	Timed           bool
	Time            time.Duration // Of one lookup. 0 if it didn't answer.
	Fastest         bool
	Saved           bool // Typed in here, so it can be removed.
	Home            bool // Has a private address, so it only answers on its own network.
	NoIPv6          bool // This network has IPv6 and the DNS has no address for it.
}

// Status is what the page shows.
type Status struct {
	Card    string // What Windows calls the adapter.
	Choices []Choice
	Mode    Mode
	Modes   []Mode // To pick from.
	Doing   Step
	Busy    bool   // With any step.
	Changed bool   // By CrayonKat, so Reset can put it back.
	Before  string // What the PC had, in words.
	Locked  error  // Why it can't be changed from here.
	Note    string // What to know about the last change, though it worked.
	Err     error
}

// Step is what a change is waiting for.
type Step string

const (
	Trying Step = "trying" // If the network lets the encrypted one through.
	Asking Step = "asking" // Windows asks, or it isn't done yet.
)

// change is what CrayonKat did to an adapter. It's saved, to go back after a
// restart too. No servers means automatic.
type change struct {
	Before []server `json:"before"` // Before the first one.
	Was    []server `json:"was"`    // Right before the latest one.
	Set    []server `json:"set"`    // The latest one.
	// Listed are the servers CrayonKat put on the list for TLS, which Windows
	// keeps for the whole PC. Only those are ever taken off again.
	Listed []netip.Addr `json:"listed,omitempty"`
}

// left is true for servers this change can have left behind. It's written before
// Windows asks, and nobody may be there anymore to see how it ended. So it can
// be the old ones, the new ones, or the new ones for IPv4 only. How they're asked
// can be half done too, but it's never a way that's in neither. TLS doesn't
// count: that changes here too when it's changed on another adapter.
func (c change) left(set []server) bool {
	same := func(list []server) bool { return slices.Equal(addrsOf(set), addrsOf(list)) }
	return (same(c.Set) || same(c.Was) || same(slices.Concat(only4(c.Set), only6(c.Was)))) &&
		!slices.ContainsFunc(set, func(s server) bool {
			like := func(o server) bool { return o.addr == s.addr && noTLS(o) == noTLS(s) }
			return !slices.ContainsFunc(c.Set, like) && !slices.ContainsFunc(c.Was, like)
		})
}

func noTLS(s server) server {
	if s.how() == TLS {
		return server{addr: s.addr}
	}
	return s
}

// Switch changes the DNS. Make one with New.
type Switch struct {
	sys    system
	lookUp func(ctx context.Context, server string) (time.Duration, error)
	try    func(ctx context.Context, s server) error // The encrypted way.
	hows   []How
	path   string
	within time.Duration // How long Windows gets to take a change.

	mu    sync.Mutex
	busy  bool
	doing Step
	err   error
	note  string
	saved map[string]change // By adapter. Never changed in place.
	times map[netip.Addr]time.Duration

	mine    []saved // Typed in by hand. Never changed in place.
	mineErr error   // Why they can't be saved.
}

func newSwitch(path string, sys system, lookUp func(context.Context, string) (time.Duration, error)) *Switch {
	s := &Switch{sys: sys, lookUp: lookUp, path: path, within: 10 * time.Second, hows: []How{UDP}}
	s.try = func(ctx context.Context, v server) error { return tryServer(ctx, v, nil) }
	if path == "" {
		return s
	}
	s.readMine()
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &s.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.saved = nil
		slog.Warn("saved DNS unreadable", "file", path, "err", err)
	}
	// v0.4.0 could save the WARP app's own DNS as the old one. Nobody answers
	// there once it's off.
	for id, c := range s.saved {
		if slices.ContainsFunc(c.Before, isWarp) {
			c.Before = nil
			s.saved[id] = c
		}
	}
	return s
}

// Status reads the DNS from Windows every time, so a change made there shows
// up too.
func (s *Switch) Status() Status {
	c, err := s.card()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Card: c.name, Busy: s.busy, Doing: s.doing, Locked: c.locked, Err: s.err, Note: s.note, Choices: s.choices(c), Mode: mode(c), Modes: s.modes()}
	if errors.Is(c.locked, ErrWarp) {
		for i := range st.Choices {
			st.Choices[i].On = false // WARP's is asked, whatever is set here.
		}
	}
	if last, ok := s.last(c); ok {
		st.Changed, st.Before = true, s.words(c, last.Before)
	}
	if err != nil {
		st.Err, st.Choices = err, nil
	}
	return st
}

// card is the adapter. It's locked with WARP's DNS, or with one that couldn't be
// saved.
func (s *Switch) card() (card, error) {
	c, err := s.sys.card()
	// While it's on, WARP puts itself in as the DNS. That's nothing to save: once
	// it's off, nobody answers there.
	if err == nil && slices.ContainsFunc(c.set, isWarp) {
		c.set, c.locked = nil, ErrWarp
		return c, nil
	}
	if back, bad := parseServers(join(c.set)); err == nil && c.locked == nil && (bad != nil || !slices.Equal(back, c.set)) {
		c.locked = errOdd
	}
	return c, err
}

// withoutOurs is what's set on an adapter, without the TLS it only has because
// CrayonKat put the same servers on the list for another one. Needs s.mu.
func (s *Switch) withoutOurs(c card) []server {
	out := slices.Clone(c.set)
	for i, v := range out {
		for id, other := range s.saved {
			if id != c.id && slices.Contains(other.Listed, v.addr) {
				out[i] = noTLS(v)
			}
		}
	}
	return out
}

// unlist are the servers to take off the list for TLS: CrayonKat put them there,
// and with this change no adapter asks them that way anymore. Needs s.mu.
func (s *Switch) unlist() []netip.Addr {
	var ours []netip.Addr
	wanted := map[netip.Addr]bool{}
	for _, c := range s.saved {
		ours = append(ours, c.Listed...)
		for _, v := range c.Set {
			wanted[v.addr] = wanted[v.addr] || v.how() == TLS
		}
	}
	slices.SortFunc(ours, netip.Addr.Compare)
	return slices.DeleteFunc(slices.Compact(ours), func(a netip.Addr) bool { return wanted[a] || !s.sys.listed(a) })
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

// words says which DNS these servers are. Needs s.mu.
func (s *Switch) words(c card, servers []server) string {
	c.set = servers
	switch id := s.chosen(c); id {
	case Auto:
		if c.fixed {
			return "None"
		}
		return "Automatic"
	case Own:
		return servers[0].addr.String()
	default:
		v, _ := s.service(id)
		name := v.name
		if h := howAll(servers); h != UDP {
			name += " over " + strings.ToUpper(string(h))
		}
		return name
	}
}

// choices are all DNS to pick on this adapter. Needs s.mu.
func (s *Switch) choices(c card) []Choice {
	now := s.chosen(c)
	var list []Choice
	switch {
	case !c.fixed:
		list = []Choice{{ID: Auto, Name: "Automatic", About: "Uses the DNS server from your router", Addrs: c.given}}
	case now == Auto:
		list = []Choice{{ID: Auto, Name: "None", About: "No DNS server is set on this PC"}}
	}
	for _, v := range s.all() {
		reach := v.v4
		if c.only6 && len(v.v6) > 0 {
			reach = v.v6
		}
		list = append(list, Choice{ID: v.id, Name: v.name, About: v.about, Addrs: reach, Saved: v.own(),
			Home:   slices.ContainsFunc(slices.Concat(v.v4, v.v6), netip.Addr.IsPrivate),
			NoIPv6: c.ipv6 && len(v.v6) == 0})
	}
	if own := s.own(c); len(own) > 0 {
		if six := only6(own); c.only6 && len(six) > 0 {
			own = six
		}
		list = append(list, Choice{ID: Own, Name: "Your own", About: "Previously set in Windows", Addrs: addrsOf(own)})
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
func (s *Switch) own(c card) []server {
	if s.chosen(c) == Own {
		return c.set
	}
	was := c
	was.set = s.saved[c.id].Before
	if s.chosen(was) == Own {
		return was.set
	}
	return nil
}

// chosen is the ID of the DNS that's set on an adapter.
// A service set for only one of IPv4 and IPv6 counts as someone's own, so it can
// be picked to set the other one too. The same if only some of it is encrypted.
// A saved one without IPv6 has nothing to add. Needs s.mu.
func (s *Switch) chosen(c card) string {
	if len(c.set) == 0 {
		return Auto
	}
	for _, v := range s.mine {
		if slices.Equal(c.set, unsafely(v.service().on(c))) {
			return v.ID
		}
	}
	if len(only4(c.set)) == 0 || c.ipv6 && len(only6(c.set)) == 0 || howAll(c.set) == "" {
		return Own
	}
	return whose(c.set)
}

// whose is the ID of the built-in service that all of the servers belong to.
func whose(set []server) string {
	for _, v := range services {
		if len(set) > 0 && !slices.ContainsFunc(set, func(s server) bool { return !slices.Contains(v.v4, s.addr) && !slices.Contains(v.v6, s.addr) }) {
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

// how is the way the service of an adapter is asked. The router's or someone's own
// DNS says nothing about the next one, so that starts with UDP. Needs s.mu.
func (s *Switch) how(c card) How {
	if s.isService(s.chosen(c)) {
		return howAll(c.set)
	}
	return UDP
}

// isService needs s.mu.
func (s *Switch) isService(id string) bool {
	_, ok := s.service(id)
	return ok
}

// Pick changes the DNS and keeps how it's asked. It returns right away: Windows
// asks first, and Status tells when it's done, or why not.
func (s *Switch) Pick(id string) error {
	c, err := s.card()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return ErrBusy
	}
	return s.pick(c, id, s.how(c))
}

// Forget drops the last error, for when someone went on with something else.
func (s *Switch) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.note = nil, ""
}

// pick starts the change. Needs s.mu, and that nothing else is going on.
func (s *Switch) pick(c card, id string, h How) error {
	v, isService := s.service(id)
	if v.own() {
		h = UDP // It has no address for the encrypted ways.
	}
	servers, err := s.servers(c, id, h)
	if err != nil {
		return err
	}
	if c.locked != nil {
		return c.locked
	}
	s.err, s.note = nil, ""
	if id == s.chosen(c) && (!isService || h == s.how(c)) || slices.Equal(servers, c.set) {
		return nil
	}
	old, had := s.saved[c.id]
	last, ok := s.last(c)
	if !ok {
		last.Before = s.withoutOurs(c)
	}
	last.Was, last.Set = c.set, servers
	last.Listed = slices.Clone(s.saved[c.id].Listed)
	for _, v := range servers {
		if v.how() == TLS && !s.sys.listed(v.addr) && !slices.Contains(last.Listed, v.addr) {
			last.Listed = append(last.Listed, v.addr)
		}
	}
	// Before the change: without it there'd be no way back.
	if err := s.keep(c.id, last); err != nil {
		return err
	}
	// Going back isn't tried: that has to work with a broken DNS too.
	first := isService && (h != UDP || v.own())
	drop := s.unlist()
	s.busy, s.doing = true, Asking
	if first {
		s.doing = Trying
	}
	go func() {
		var err error
		var note string
		cached := false
		if first {
			note, err = s.tryFirst(c, servers, h)
		}
		never := err != nil
		if err == nil {
			cached = s.sys.remember()
			err = s.apply(c.id, servers, drop)
		}
		if err == nil && cached && !s.forgotten() {
			note = strings.TrimSpace(note + " Windows still remembers old addresses. Press Clear cache to remove them.")
		}
		if err != nil {
			slog.Warn("change the DNS", "adapter", c.name, "to", id, "err", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		// If it surely never happened, it goes out of the file again. Otherwise the
		// next change on another adapter would think the old servers aren't used
		// anymore. When Windows is only late, it stays.
		if never || errors.Is(err, ErrDeclined) {
			if failed := s.putBack(c.id, old, had); failed != nil {
				slog.Warn("save the DNS", "err", failed)
			}
		}
		if err == nil {
			if failed := s.forget(drop); failed != nil {
				slog.Warn("save the DNS", "err", failed)
			}
		}
		s.busy, s.doing, s.err = false, "", err
		if err == nil {
			s.note = note
		}
	}()
	return nil
}

// tryFirst makes sure somebody answers. If not, the PC would be without any DNS:
// Windows doesn't go back to the old one, or to UDP, by itself. note says which
// ones are silent when it goes on anyway.
func (s *Switch) tryFirst(c card, servers []server, h How) (note string, err error) {
	defer func() {
		s.mu.Lock()
		s.doing = Asking
		s.mu.Unlock()
	}()
	if h == UDP {
		return s.tryAll(servers)
	}
	reachable := only4(servers)
	if c.only6 {
		reachable = only6(servers)
	}
	var failed []error
	for _, v := range reachable {
		err := s.try(context.Background(), v)
		if err == nil {
			return "", nil
		}
		failed = append(failed, err)
	}
	slog.Warn("try the encrypted DNS", "how", h, "err", errors.Join(failed...))
	return "", fmt.Errorf("this DNS server doesn't answer over %s on this network, so nothing was changed", strings.ToUpper(string(h)))
}

// tryAll asks the ones someone typed in, each of them: a typing mistake in the
// second one would only be noticed on the day the first one is off.
func (s *Switch) tryAll(servers []server) (note string, err error) {
	failed := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, v := range servers {
		wg.Go(func() { failed[i] = s.try(context.Background(), v) })
	}
	wg.Wait()
	var silent []string
	for i, v := range servers {
		if failed[i] != nil {
			silent = append(silent, v.addr.String())
		}
	}
	if len(silent) == 0 {
		return "", nil
	}
	slog.Warn("try the new DNS", "err", errors.Join(failed...))
	if len(silent) == len(servers) {
		return "", errors.New("this DNS server doesn't answer on this network, so nothing was changed")
	}
	return "It works, but there's no answer from " + strings.Join(silent, " and ") + ".", nil
}

// servers are the ones behind an ID, none for automatic. Needs s.mu.
func (s *Switch) servers(c card, id string, h How) ([]server, error) {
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
	if v, ok := s.service(id); ok {
		return with(v.on(c), map[How]string{HTTPS: v.https, TLS: v.tls}[h]), nil
	}
	return nil, ErrUnknown
}

// keep saves the change of one adapter, unless it can't be written. Needs s.mu.
func (s *Switch) keep(card string, last change) error { return s.putBack(card, last, true) }

// putBack saves what an adapter had in the file, or that it had nothing. Needs s.mu.
func (s *Switch) putBack(card string, last change, had bool) error {
	next := maps.Clone(s.saved)
	if next == nil {
		next = map[string]change{}
	}
	next[card] = last
	if !had {
		delete(next, card)
	}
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

// forget takes servers out of what CrayonKat put on the list for TLS. If someone
// adds one of them later, it's theirs. Needs s.mu.
func (s *Switch) forget(gone []netip.Addr) error {
	for id, c := range s.saved {
		was := len(c.Listed)
		c.Listed = slices.DeleteFunc(slices.Clone(c.Listed), func(a netip.Addr) bool { return slices.Contains(gone, a) })
		if len(c.Listed) == was {
			continue
		}
		if err := s.keep(id, c); err != nil {
			return err
		}
	}
	return nil
}

// apply asks for it and waits until Windows has it. The helper can't say if it
// worked, so the setting itself is what counts.
func (s *Switch) apply(id string, servers []server, drop []netip.Addr) error {
	err := s.sys.ask(id, servers, drop)
	if errors.Is(err, elevate.ErrDeclined) {
		return ErrDeclined
	}
	if err != nil {
		return err
	}
	for until := time.Now().Add(s.within); time.Now().Before(until); time.Sleep(200 * time.Millisecond) {
		if c, err := s.sys.card(); err == nil && c.id == id && same(c.set, servers) {
			return nil
		}
	}
	return errNotTaken
}

// same is slices.Equal. The host and port of TLS can be written in two ways.
func same(a, b []server) bool {
	return slices.EqualFunc(a, b, func(x, y server) bool {
		if x.how() == TLS && y.how() == TLS {
			xName, xPort := x.tlsHost()
			yName, yPort := y.tlsHost()
			return x.addr == y.addr && x.soft == y.soft && xName == yName && xPort == yPort
		}
		return x == y
	})
}

// Compare looks up a few well known names with every DNS there is to pick.
func (s *Switch) Compare(ctx context.Context) error {
	c, err := s.card()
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
