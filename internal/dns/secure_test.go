package dns

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/aL3xyy/crayonkat/internal/elevate"
)

const (
	cfHTTPS = "=https://cloudflare-dns.com/dns-query"
	cfTLS   = "=tls://one.one.one.one"
)

func texts(list []server) string { return join(list) }

func secureSwitch(path string, f *fake) *Switch {
	s := newSwitch(path, f, nil)
	s.hows = []How{UDP, HTTPS, TLS}
	s.try = func(context.Context, server) error { return nil }
	return s
}

func TestDNSModes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		setMode(t, s, OnlyHTTPS)
		if got, want := texts(f.asked[0]), "1.1.1.1"+cfHTTPS+",1.0.0.1"+cfHTTPS; got != want {
			t.Errorf("asked for %s\nwant %s", got, want)
		}
		if st := s.Status(); on(st) != "cloudflare" || st.Mode != OnlyHTTPS || st.Err != nil {
			t.Errorf("%q on in %s, %v", on(st), st.Mode, st.Err)
		}
		// Another way to ask the same servers.
		setMode(t, s, OnlyTLS)
		if st := s.Status(); texts(f.now.set) != "1.1.1.1"+cfTLS+",1.0.0.1"+cfTLS || st.Mode != OnlyTLS || on(st) != "cloudflare" {
			t.Errorf("TLS: %s, %+v", texts(f.now.set), st)
		}
		// Another service keeps the mode.
		pick(t, s, "google")
		if st := s.Status(); st.Mode != OnlyTLS || !strings.HasPrefix(texts(f.now.set), "8.8.8.8=tls://dns.google,") {
			t.Errorf("Google: %s in %s", texts(f.now.set), st.Mode)
		}
		if err := s.SetMode("carrier pigeon"); !errors.Is(err, errNoMode) {
			t.Errorf("unknown one: %v", err)
		}
		if err := s.SetMode(OnlyTLS); err != nil || s.Status().Busy {
			t.Errorf("the same again: %v", err)
		}
		setMode(t, s, Off)
		if st := s.Status(); texts(f.now.set) != "8.8.8.8,8.8.4.4" || st.Mode != Off {
			t.Errorf("off: %s in %s", texts(f.now.set), st.Mode)
		}
	})
}

func setMode(t *testing.T, s *Switch, m Mode) {
	t.Helper()
	if err := s.SetMode(m); err != nil {
		t.Fatal(err)
	}
	if !s.Status().Busy {
		t.Error("not busy")
	}
	time.Sleep(time.Minute)
	if s.Status().Busy {
		t.Error("still busy")
	}
}

// The WARP app puts itself in as the DNS. Reset must never go back to that:
// nobody answers there once it's off.
func TestWarpAppIsOn(t *testing.T) {
	for _, theirs := range []string{"127.0.2.2,127.0.2.3", "1.1.1.1,fd01:db8:1111::2"} {
		s := secureSwitch("", &fake{now: setTo(t, theirs)})
		if st := s.Status(); !errors.Is(st.Locked, ErrWarp) || on(st) != "" || strings.Contains(ids(st), Own) {
			t.Errorf("%s: %+v", theirs, st)
		}
		if err := s.SetMode(OnlyHTTPS); !errors.Is(err, ErrWarp) || len(s.saved) != 0 {
			t.Errorf("%s: %v, saved %v", theirs, err, s.saved)
		}
	}
}

// Clicking No on one adapter must not cost it its TLS later.
func TestNoKeepsTLS(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		setMode(t, s, OnlyTLS)
		f.err = elevate.ErrDeclined
		pick(t, s, "google")
		f.err = nil
		f.now = card{id: "{B}", name: "WiFi"}
		pick(t, s, "quad9")
		if !slices.Equal(f.list, addrs("1.1.1.1", "1.0.0.1")) {
			t.Errorf("the cable still needs its own: %v", f.list)
		}
	})
}

// TLS that an adapter only has because of another one isn't what it had before.
func TestResetWithoutOthersTLS(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		setMode(t, s, OnlyTLS)
		f.now = card{id: "{B}", name: "WiFi", set: setTo(t, "1.1.1.1"+cfTLS+",1.0.0.1"+cfTLS).set}
		pick(t, s, "google")
		pick(t, s, Reset)
		if got := texts(f.now.set); got != "1.1.1.1,1.0.0.1" {
			t.Errorf("back to %s", got)
		}
	})
}

// A network that blocks it would leave the PC without any DNS.
func TestHowIsTriedFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch("", f)
		var tried []string
		s.try = func(_ context.Context, v server) error {
			tried = append(tried, v.String())
			return errors.New("blocked")
		}
		setMode(t, s, OnlyTLS)
		if st := s.Status(); len(f.asked) != 0 || on(st) != Auto || st.Err == nil || !strings.Contains(st.Err.Error(), "TLS") || st.Changed {
			t.Errorf("asked %v, %+v", f.asked, st)
		}
		if len(tried) != 2 {
			t.Errorf("tried %v, want both servers", tried)
		}
		// One that answers is enough.
		s.try = func(_ context.Context, v server) error {
			if v.addr.String() == "1.1.1.1" {
				return errors.New("down")
			}
			return nil
		}
		setMode(t, s, OnlyTLS)
		if on(s.Status()) != "cloudflare" {
			t.Error("the second one answers")
		}
		// Going back always works.
		s.try = func(context.Context, server) error { return errors.New("blocked") }
		pick(t, s, Reset)
		if on(s.Status()) != Auto {
			t.Error("no way back")
		}
	})
}

// What someone had set in Windows comes back the same, encryption and all.
func TestResetKeepsTheWay(t *testing.T) {
	for _, had := range []string{
		"1.1.1.1" + cfHTTPS + ",1.0.0.1" + cfHTTPS,
		"94.140.14.14=https://dns.adguard-dns.com/dns-query,94.140.15.15=auto",
		"9.9.9.9~https://dns.quad9.net/dns-query",
		"94.140.14.14=tls://dns.adguard-dns.com:8853",
		"1.1.1.1,1.0.0.1",
	} {
		synctest.Test(t, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "dns.json")
			c := cable()
			var err error
			if c.set, err = parseServers(had); err != nil {
				t.Fatal(err)
			}
			f := &fake{now: c}
			s := secureSwitch(path, f)
			pick(t, s, "google")
			s = secureSwitch(path, f)
			pick(t, s, Reset)
			if got := texts(f.now.set); got != had || s.Status().Changed {
				t.Errorf("had %s, got %s", had, got)
			}
		})
	}
}

// Only one of them is encrypted: the other half still goes out in the open.
func TestHalfEncryptedIsNotIt(t *testing.T) {
	c := cable()
	c.set, _ = parseServers("1.1.1.1" + cfHTTPS + ",1.0.0.1")
	if got := newSwitch("", &fake{}, nil).chosen(c); got != Own {
		t.Errorf("%q", got)
	}
}

// Files from before there was more than an address.
func TestReadsOldFile(t *testing.T) {
	var c change
	if err := json.Unmarshal([]byte(`{"before":["94.140.14.14"],"was":null,"set":["1.1.1.1","2606:4700:4700::1111"]}`), &c); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Before, plain("94.140.14.14")) || !slices.Equal(c.Set, plain("1.1.1.1", "2606:4700:4700::1111")) {
		t.Errorf("%+v", c)
	}
}

func TestParseSecureOrder(t *testing.T) {
	const id = "{4F219115-5BB4-402F-A08A-5E9BD352B2A4}"
	good := id + "/1.1.1.1" + cfHTTPS + ",2606:4700:4700::1111" + cfTLS + ",9.9.9.9=auto;8.8.8.8,2620:fe::fe"
	card, list, drop, err := parseOrder(good)
	if err != nil || order(card, list, drop) != good {
		t.Errorf("%v %v", list, err)
	}
	for _, bad := range []string{
		"=", "=http://example.com/dns-query", "=https://", "=https://example.com", ";", ";8.8.8.8;", ";8.8.8.8=auto", ";example.com", "=https://example.com/a b", `=https://example.com/"`,
		"=https://user@example.com/q", "=tls://example.com/x", "=tls://example.com:0", "=tls://example.com:99999", "=tls://a b", "=tls://-a", "=tls://x&calc",
		"~", "=quic://example.com", "=https://example.com/" + strings.Repeat("a", 300),
	} {
		if _, _, _, err := parseOrder(id + "/1.1.1.1" + bad); err == nil {
			t.Errorf("took %q", bad)
		}
	}
}

// answer is a DNS server's reply to query.
func answer(t *testing.T, query []byte, code dnsmessage.RCode) []byte {
	var m dnsmessage.Message
	if err := m.Unpack(query); err != nil {
		t.Error(err)
		return nil
	}
	m.Response, m.RCode = true, code
	if code == dnsmessage.RCodeSuccess {
		m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Class: dnsmessage.ClassINET, TTL: 1}, Body: &dnsmessage.AResource{A: [4]byte{192, 0, 2, 1}}}}
	}
	out, err := m.Pack()
	if err != nil {
		t.Error(err)
	}
	return out
}

func TestTry(t *testing.T) {
	var code atomic.Uint32 // An RCode.
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/dns-message" || r.URL.Path != "/dns-query" {
			t.Errorf("%s %s %v", r.Method, r.URL, r.Header)
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(answer(t, body, dnsmessage.RCode(code.Load())))
	}))
	defer web.Close()
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: web.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			var n [2]byte
			if _, err := io.ReadFull(c, n[:]); err == nil {
				q := make([]byte, binary.BigEndian.Uint16(n[:]))
				_, _ = io.ReadFull(c, q)
				a := answer(t, q, dnsmessage.RCode(code.Load()))
				_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
			}
			_ = c.Close()
		}
	}()
	pool := x509.NewCertPool()
	pool.AddCert(web.Certificate())
	port := func(a net.Addr) string { _, p, _ := net.SplitHostPort(a.String()); return p }
	https, dot := "127.0.0.1=https://example.com:"+port(web.Listener.Addr())+"/dns-query", "127.0.0.1=tls://example.com:"+port(l.Addr())
	for _, one := range []string{https, dot} {
		list, err := parseServers(one)
		if err != nil {
			t.Fatal(err)
		}
		code.Store(uint32(dnsmessage.RCodeSuccess))
		if err := tryServer(t.Context(), list[0], pool); err != nil {
			t.Errorf("%s: %v", one, err)
		}
		if tryServer(t.Context(), list[0], nil) == nil {
			t.Errorf("%s: took a certificate nobody signed", one)
		}
		code.Store(uint32(dnsmessage.RCodeRefused))
		if tryServer(t.Context(), list[0], pool) == nil {
			t.Errorf("%s: took a refusal", one)
		}
	}
	list, _ := parseServers(strings.Replace(dot, "example.com", "other.test", 1))
	code.Store(uint32(dnsmessage.RCodeSuccess))
	if tryServer(t.Context(), list[0], pool) == nil {
		t.Error("took the certificate of another name")
	}
}

func setTo(t *testing.T, list string) card {
	t.Helper()
	c := cable()
	var err error
	if c.set, err = parseServers(list); err != nil {
		t.Fatal(err)
	}
	return c
}

// With a way back to UDP it isn't really encrypted, so the strict one can be picked.
func TestFallbackIsNotEncrypted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, way := range []string{"~https://cloudflare-dns.com/dns-query", "~tls://one.one.one.one"} {
			f := &fake{now: setTo(t, "1.1.1.1"+way+",1.0.0.1"+way)}
			s := secureSwitch("", f)
			if got := on(s.Status()); got != Own {
				t.Fatalf("%s: %q on", way, got)
			}
			setMode(t, s, OnlyHTTPS)
			if got := texts(f.now.set); got != "1.1.1.1"+cfHTTPS+",1.0.0.1"+cfHTTPS {
				t.Errorf("%s: became %s", way, got)
			}
			pick(t, s, Reset)
			if got := texts(f.now.set); got != "1.1.1.1"+way+",1.0.0.1"+way {
				t.Errorf("%s: back to %s", way, got)
			}
		}
	})
}

// Everything Windows takes has to be readable again, or it couldn't come back.
func TestOddOnesFromWindows(t *testing.T) {
	for _, ok := range []string{
		"192.0.2.1=tls://", "192.0.2.1=https://dns.example.com/", "192.0.2.1=https://dns.example.com/a+b:c",
		"2606:4700:4700::1111=https://[2606:4700:4700::1111]/dns-query",
	} {
		if list, err := parseServers(ok); err != nil || join(list) != ok {
			t.Errorf("%s: %v %v", ok, list, err)
		}
	}
	// And if one isn't, nothing is touched.
	c := cable()
	c.set = []server{{addr: addrs("192.0.2.1")[0], way: "https://dns.example.com/a,b"}}
	path := filepath.Join(t.TempDir(), "dns.json")
	s := secureSwitch(path, &fake{now: c})
	if err := s.Pick("google"); !errors.Is(err, errOdd) || s.Status().Busy || !errors.Is(s.Status().Locked, errOdd) {
		t.Errorf("odd one: %v", err)
	}
}

// Someone turns on encryption in the Windows settings, for the same servers.
// That's theirs, so Reset must not take it away.
func TestEncryptedInWindowsLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: setTo(t, "1.1.1.1,1.0.0.1"), err: elevate.ErrDeclined}
		s := secureSwitch("", f)
		pick(t, s, "google")
		f.err = nil
		theirs := setTo(t, "1.1.1.1"+cfHTTPS+",1.0.0.1"+cfHTTPS).set
		f.set(theirs)
		if s.Status().Changed {
			t.Error("the change in Windows wasn't ours")
		}
		pick(t, s, "quad9")
		pick(t, s, Reset)
		if !slices.Equal(f.now.set, theirs) {
			t.Errorf("back to %s", texts(f.now.set))
		}
	})
}

// Windows keeps the list for TLS for the whole PC, so what's done on one adapter
// must not take it from another, and what someone put there stays.
func TestListForTLSIsShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ours, dock := addrs("1.1.1.1", "1.0.0.1"), addrs("9.9.9.9")
		f := &fake{now: cable(), list: slices.Clone(dock)}
		s := secureSwitch("", f)
		setMode(t, s, OnlyTLS)
		pick(t, s, Reset)
		if !slices.Equal(f.list, dock) {
			t.Errorf("nobody else needs ours: %v", f.list)
		}
		setMode(t, s, OnlyTLS)
		wire := f.now
		f.now = card{id: "{B}", name: "WiFi"}
		setMode(t, s, OnlyHTTPS) // The same servers another way.
		pick(t, s, Reset)
		for _, a := range ours {
			if !slices.Contains(f.list, a) {
				t.Errorf("the cable still needs %v", a)
			}
		}
		// Quad9 was there before, so it's still there after it was used.
		pick(t, s, "quad9")
		setMode(t, s, OnlyTLS)
		pick(t, s, Reset)
		if !slices.Contains(f.list, dock[0]) {
			t.Error("took off what someone put there")
		}
		// Another adapter turned TLS off for the same servers. Here that reads like
		// a change, but the way back stays.
		f.now = wire
		f.set(unsafely(addrsOf(wire.set)))
		if st := s.Status(); !st.Changed || st.Before != "Automatic" {
			t.Errorf("no way back: %+v", st)
		}
	})
}

// With the router still asked over IPv6, someone can read along.
func TestOnlyIPv4IsNotEncrypted(t *testing.T) {
	c := setTo(t, "1.1.1.1=https://cloudflare-dns.com/dns-query,1.0.0.1=https://cloudflare-dns.com/dns-query")
	if m := mode(c); m != OnlyHTTPS {
		t.Errorf("without IPv6: %q", m)
	}
	c.ipv6 = true
	if m := mode(c); m != Off {
		t.Errorf("with IPv6 and no server for it: %q", m)
	}
	c = setTo(t, "2606:4700:4700::1111=https://cloudflare-dns.com/dns-query")
	c.ipv6 = true
	if m := mode(c); m != Off {
		t.Errorf("only for IPv6: %q", m)
	}
}

// What someone puts on the list for TLS later is theirs, even if CrayonKat once
// had the same server there.
func TestLaterTLSIsNotOurs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		s := secureSwitch(filepath.Join(t.TempDir(), "dns.json"), f)
		setMode(t, s, OnlyTLS)
		pick(t, s, Reset)
		if len(f.list) != 0 {
			t.Fatalf("still on the list after Reset: %v", f.list)
		}
		f.list = addrs("1.1.1.1")
		pick(t, s, "google")
		if len(f.drop) != 0 || !f.listed(addrs("1.1.1.1")[0]) {
			t.Errorf("took off someone else's entry: %v", f.drop)
		}
	})
}

// v0.4.0 could save the WARP app's own DNS as what the PC had before.
func TestOldFileWithWarp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "dns.json")
		old := `{"{A}":{"before":["127.0.2.2","127.0.2.3"],"was":["127.0.2.2","127.0.2.3"],"set":["8.8.8.8","8.8.4.4"]}}`
		if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		f := &fake{now: cable()}
		f.now.set = plain("8.8.8.8", "8.8.4.4")
		s := secureSwitch(path, f)
		if st := s.Status(); st.Before != "Automatic" || strings.Contains(ids(st), Own) {
			t.Errorf("before %q, choices %s", st.Before, ids(st))
		}
		pick(t, s, Reset)
		if len(f.now.set) != 0 {
			t.Errorf("reset to %s", texts(f.now.set))
		}
	})
}

// Encrypting keeps the service, also when IPv6 came later.
func TestModeKeepsTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{now: cable()}
		f.now.set, f.now.ipv6 = plain("9.9.9.9", "149.112.112.112"), true
		s := secureSwitch("", f)
		setMode(t, s, OnlyHTTPS)
		if st := s.Status(); on(st) != "quad9" || st.Mode != OnlyHTTPS {
			t.Errorf("%q in %s", on(st), st.Mode)
		}
	})
}

// On a network without IPv4 only the IPv6 servers can answer. The IPv4 ones are
// set too, for the next network.
func TestOnlyIPv6(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		here := cable()
		here.given, here.ipv6, here.only6 = nil, true, true
		f := &fake{now: here}
		s := secureSwitch("", f)
		reach := func(a netip.Addr) error {
			if a.Is4() {
				return errors.New("no way there")
			}
			return nil
		}
		s.try = func(_ context.Context, v server) error { return reach(v.addr) }
		s.lookUp = func(_ context.Context, to string) (time.Duration, error) {
			return 20 * time.Millisecond, reach(netip.MustParseAddrPort(to).Addr())
		}
		if err := s.Compare(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, c := range s.Status().Choices {
			if c.ID == Auto {
				continue
			}
			if !c.Timed || c.Time == 0 || !c.Addrs[0].Is6() {
				t.Errorf("%s: %v in %v, want its IPv6 address", c.ID, c.Addrs, c.Time)
			}
		}
		setMode(t, s, OnlyHTTPS)
		if st := s.Status(); st.Mode != OnlyHTTPS || on(st) != "cloudflare" || st.Err != nil {
			t.Fatalf("%+v", st)
		}
		if got := f.now.set; len(only4(got)) != 2 || len(only6(got)) != 2 {
			t.Errorf("set %s, want both kinds", texts(got))
		}
	})
}
