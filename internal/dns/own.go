package dns

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/files"
)

const (
	maxSaved = 20
	maxName  = 40
	// ownID starts the ID of every saved DNS, so none can be "reset" or "google".
	ownID = "my-"
)

var (
	errTooMany  = fmt.Errorf("you can save up to %d DNS servers. Remove one first", maxSaved)
	errNoSecure = errors.New("your own DNS server can't be encrypted yet. Choose Cloudflare, Google or Quad9 first")
	errNoClear  = errors.New("windows needs your permission to clear the cache. Press it again and click Yes")
)

// Typed is what someone put into the form.
type Typed struct {
	Name             string
	V4, V4b, V6, V6b string
}

// Wrong says what's wrong with each field of the form: name, v4, v4b, v6 or v6b.
type Wrong map[string]string

func (w Wrong) Error() string { return "check the marked fields" }

// saved is a DNS someone typed in, as it's in the file.
type saved struct {
	ID   string       `json:"id"`
	Name string       `json:"name"`
	V4   []netip.Addr `json:"v4"`
	V6   []netip.Addr `json:"v6,omitempty"`
}

func (v saved) service() service { return service{id: v.ID, name: v.Name, v4: v.V4, v6: v.V6} }

// own is true for a service someone typed in.
func (v service) own() bool { return strings.HasPrefix(v.id, ownID) }

// on are its addresses for an adapter.
func (v service) on(c card) []netip.Addr {
	if c.ipv6 {
		return slices.Concat(v.v4, v.v6)
	}
	return v.v4
}

// all are the services to pick from, the built-in ones first. Needs s.mu.
func (s *Switch) all() []service {
	list := slices.Clone(services)
	for _, v := range s.mine {
		list = append(list, v.service())
	}
	return list
}

// service finds one by its ID. Needs s.mu.
func (s *Switch) service(id string) (service, bool) {
	all := s.all()
	i := slices.IndexFunc(all, func(v service) bool { return v.id == id })
	if i < 0 {
		return service{}, false
	}
	return all[i], true
}

// Add saves a DNS under a name and returns its ID. It isn't asked for anything
// yet: the one at home can be typed in at work. The error is a Wrong if a field
// has to be changed.
func (s *Switch) Add(t Typed) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.mine) >= maxSaved {
		return "", errTooMany
	}
	v, wrong := s.read(t)
	if len(wrong) > 0 {
		return "", wrong
	}
	v.ID = ownID + strings.ToLower(rand.Text())
	return v.ID, s.keepMine(append(slices.Clone(s.mine), v))
}

// Remove takes a saved DNS off the list. If the PC uses it, it goes on doing so.
func (s *Switch) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.mine), func(v saved) bool { return v.ID == id })
	if len(next) == len(s.mine) {
		return ErrUnknown
	}
	return s.keepMine(next)
}

// read checks the form. Needs s.mu.
func (s *Switch) read(t Typed) (saved, Wrong) {
	wrong := Wrong{}
	v := saved{Name: strings.TrimSpace(t.Name)}
	if err := s.checkName(v.Name); err != nil {
		wrong["name"] = err.Error()
	}
	for _, f := range []struct {
		id, text string
		six      bool
		to       *[]netip.Addr
	}{{"v4", t.V4, false, &v.V4}, {"v4b", t.V4b, false, &v.V4}, {"v6", t.V6, true, &v.V6}, {"v6b", t.V6b, true, &v.V6}} {
		text := strings.TrimSpace(f.text)
		if text == "" {
			if f.id == "v4" {
				wrong[f.id] = "enter an IPv4 address, like 192.168.1.3"
			}
			continue
		}
		a, err := parseOwn(text, f.six)
		switch {
		case err != nil:
			wrong[f.id] = err.Error()
		case slices.Contains(*f.to, a):
			wrong[f.id] = "this address is entered twice"
		default:
			*f.to = append(*f.to, a)
		}
	}
	if len(wrong) > 0 {
		return saved{}, wrong
	}
	if name, ok := s.sameAs(v); ok {
		return saved{}, Wrong{"v4": "this address belongs to " + name + ", which is already in the list"}
	}
	return v, nil
}

// sameAs finds a DNS in the list with the same IPv4 addresses. Without IPv6 only
// those are set, and then both rows would be the same one. Needs s.mu.
func (s *Switch) sameAs(v saved) (name string, ok bool) {
	if b, ok := s.service(whose(unsafely(v.V4))); ok {
		return b.name, true
	}
	for _, o := range s.mine {
		if sameAddrs(o.V4, v.V4) {
			return o.Name, true
		}
	}
	return "", false
}

func sameAddrs(a, b []netip.Addr) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.SortFunc(a, netip.Addr.Compare)
	slices.SortFunc(b, netip.Addr.Compare)
	return slices.Equal(a, b)
}

// checkName needs s.mu.
func (s *Switch) checkName(name string) error {
	if err := goodName(name); err != nil {
		return err
	}
	taken := []string{"Automatic", "None", "Your own"} // What the other rows are called.
	for _, v := range s.all() {
		taken = append(taken, v.name)
	}
	if slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, name) }) {
		return errors.New("this name is already in use")
	}
	return nil
}

func goodName(name string) error {
	switch {
	case name == "":
		return errors.New("enter a name")
	case utf8.RuneCountInString(name) > maxName:
		return fmt.Errorf("use at most %d characters", maxName)
	case strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }):
		return errors.New("use only letters, numbers and symbols")
	}
	return nil
}

// parseOwn reads one address someone typed in.
func parseOwn(text string, six bool) (netip.Addr, error) {
	kind, like := "IPv4", "192.168.1.3"
	if six {
		kind, like = "IPv6", "2606:4700:4700::1111"
	}
	a, err := netip.ParseAddr(text)
	switch {
	case err == nil && a.Zone() != "":
		return a, errors.New("remove the % and everything after it")
	case err != nil || a.Is4In6():
		return a, fmt.Errorf("this isn't an %s address. It should look like %s", kind, like)
	case a.Is4() == six:
		return a, fmt.Errorf("this isn't an %s address. Enter it in the other fields", kind)
	}
	return a, usable(a)
}

func usable(a netip.Addr) error {
	switch {
	case a.IsLinkLocalUnicast():
		return errors.New("this kind of address only works on one network adapter. Use another address of your DNS server")
	case a.IsUnspecified() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}):
		return errors.New("a DNS server can't have this address")
	case isWarp(server{addr: a}):
		return errors.New("this address belongs to the WARP app on this PC. It stops answering when you turn off WARP")
	}
	return nil
}

// readMine loads the saved ones. What's damaged is left out, and the file is kept
// under another name, because the next save replaces it.
func (s *Switch) readMine() {
	if s.path == "" {
		return
	}
	file := s.minePath()
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		// Maybe it's only locked for a moment. Saving now would lose what's in it.
		s.mineErr = fmt.Errorf("CrayonKat can't read your saved DNS servers. Start it again: %w", err)
		slog.Warn("saved DNS servers unreadable", "file", file, "err", err)
		return
	}
	// One by one, so an odd one doesn't take the others with it.
	var list []json.RawMessage
	err = json.Unmarshal(data, &list)
	for _, one := range list {
		var v saved
		bad := json.Unmarshal(one, &v)
		if bad == nil {
			bad = s.checkSaved(v)
		}
		if bad != nil {
			err = errors.Join(err, bad)
			continue
		}
		s.mine = append(s.mine, v)
	}
	if err == nil {
		return
	}
	slog.Warn("saved DNS servers damaged", "file", file, "err", err)
	if err := files.Replace(file+".damaged", data); err != nil {
		s.mineErr = fmt.Errorf("your list of DNS servers is damaged and CrayonKat can't copy it, so it saves nothing: %w", err)
		slog.Warn("keep the damaged file", "err", err)
	}
}

// checkSaved is as strict as the form, in case someone edited the file.
func (s *Switch) checkSaved(v saved) error {
	bad := fmt.Errorf("odd entry %q", v.Name)
	if !strings.HasPrefix(v.ID, ownID) || goodName(v.Name) != nil || len(v.V4) < 1 || len(v.V4) > 2 || len(v.V6) > 2 || len(s.mine) >= maxSaved {
		return bad
	}
	if _, ok := s.service(v.ID); ok {
		return bad
	}
	for _, a := range slices.Concat(v.V4, v.V6) {
		if !a.IsValid() || a.Is4In6() || a.Zone() != "" || usable(a) != nil {
			return bad
		}
	}
	if slices.ContainsFunc(v.V4, netip.Addr.Is6) || slices.ContainsFunc(v.V6, netip.Addr.Is4) {
		return bad
	}
	if _, ok := s.sameAs(v); ok {
		return bad
	}
	return nil
}

func (s *Switch) minePath() string { return strings.TrimSuffix(s.path, ".json") + "-own.json" }

// keepMine saves the list. Needs s.mu.
func (s *Switch) keepMine(next []saved) error {
	if s.mineErr != nil {
		return s.mineErr
	}
	if s.path != "" {
		data, err := json.MarshalIndent(next, "", "  ")
		if err == nil {
			err = files.Replace(s.minePath(), data)
		}
		if err != nil {
			return fmt.Errorf("save your DNS servers: %w", err)
		}
	}
	s.mine = next
	return nil
}

// ClearCache makes Windows forget the answers it remembers. It returns right
// away: Windows asks first, and Status tells when it's done.
func (s *Switch) ClearCache() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return ErrBusy
	}
	s.busy, s.doing, s.err, s.note = true, Asking, nil, ""
	go func() {
		note, err := s.clear()
		if err != nil {
			slog.Warn("clear the DNS cache", "err", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.busy, s.doing, s.err, s.note = false, "", err, note
	}()
	return nil
}

func (s *Switch) clear() (note string, err error) {
	cached := s.sys.remember()
	switch err := s.sys.askClear(); {
	case errors.Is(err, elevate.ErrDeclined):
		return "", errNoClear
	case err != nil:
		return "", err
	case !cached:
		return "CrayonKat asked Windows to clear the cache, but couldn't confirm it, because no name could be looked up.", nil
	case !s.forgotten():
		return "", errors.New("windows didn't clear its DNS cache. Try again")
	}
	return "The cache is cleared. Windows will look up every website again.", nil
}

// forgotten waits until the test name is gone. Windows says the cache is cleared
// even when it isn't, and the helper can't report back, so this is what counts.
func (s *Switch) forgotten() bool {
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(200 * time.Millisecond) {
		if !s.sys.remembers() {
			return true
		}
	}
	return false
}
