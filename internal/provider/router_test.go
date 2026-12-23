package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTitle(t *testing.T) {
	for page, want := range map[string]string{
		"<html><head><title>Example Home Gateway :</title>":        "Example Home Gateway",
		"<TITLE lang=en>\n  Archer&nbsp;C6 &amp; more \n</TITLE>":  "Archer C6 & more",
		"<title>Login</title>":                                     "",
		"<title>Router Login Page</title>":                         "",
		"<title>401 Unauthorized</title>":                          "",
		"<title>Welcome</title>":                                   "",
		"<title>FRITZ!Box</title>":                                 "FRITZ!Box",
		"<title>" + strings.Repeat("a", 90) + "</title>":           strings.Repeat("a", 40) + "…",
		"<title>http://192.0.2.1/login.html</title>":               "",
		"<title>Please log in to continue</title>":                 "",
		"<title>Anmelden</title>":                                  "",
		"<title>Iniciar sesión</title>":                            "",
		"no title at all":                                          "",
		"<title>bad \xff\xfe bytes and \x07 controls RT-1</title>": "bad bytes and controls RT-1",
	} {
		if got := title([]byte(page)); got != want {
			t.Errorf("%q: %q, want %q", page, got, want)
		}
	}
}

func TestModel(t *testing.T) {
	device := func(maker, name, number string) string {
		return `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><friendlyName>Living room</friendlyName><manufacturer>` + maker + `</manufacturer><modelName>` + name + `</modelName><modelNumber>` + number + `</modelNumber></device></root>`
	}
	for xml, want := range map[string]string{
		device("TP-Link", "Archer C6", "1.0"):                    "TP-Link Archer C6",
		device("ASUS", "ASUS RT-AX58U", ""):                      "ASUS RT-AX58U",
		device("", "RT-1", ""):                                   "RT-1",
		device("Example", "Internet Gateway Device", ""):         "",
		device("Example", "", ""):                                "",
		device("Example", "Internet Gateway Device", "1.0"):      "",
		device("Example", "", "v2"):                              "",
		device("Example", "Router", "7590"):                      "Example Router 7590",
		"<root><device><modelName>x":                             "",
		device("Example Technologies Co., Ltd.", "Router", "R7"): "Example Technologies Router R7",
	} {
		if got := model([]byte(xml)); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// fakeRouter answers on UPnP with this place of its description.
func fakeRouter(t *testing.T, location string) netip.AddrPort {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	go func() {
		buf := make([]byte, 2000)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			if location != "" && strings.HasPrefix(string(buf[:n]), "M-SEARCH * HTTP/1.1\r\n") {
				_, _ = c.WriteTo([]byte("HTTP/1.1 200 OK\r\nST: upnp:rootdevice\r\nLocation: "+location+"\r\n\r\n"), from)
			}
		}
	}()
	return netip.MustParseAddrPort(c.LocalAddr().String())
}

func TestAskRouter(t *testing.T) {
	var s *httptest.Server
	elsewhere := "http://127.0.0.2:1"
	if l, err := net.Listen("tcp", "127.0.0.2:0"); err == nil { // macOS only has 127.0.0.1.
		stranger := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("asked somebody else than the router") })}}
		stranger.Start()
		defer stranger.Close()
		elsewhere = stranger.URL
	}
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/desc.xml":
			fmt.Fprint(w, "<root><device><modelName>RT-1</modelName></device></root>")
		case "/away":
			http.Redirect(w, r, elsewhere, http.StatusFound)
		case "/moved":
			http.Redirect(w, r, "/", http.StatusFound)
		default:
			fmt.Fprint(w, "<title>Page of RT-2</title>")
		}
	}))
	defer s.Close()
	for _, tt := range []struct{ name, location, page, want string }{
		{"by UPnP", s.URL + "/desc.xml", "/", "RT-1"},
		{"only its page", "", "/", "Page of RT-2"},
		{"the page moved", "", "/moved", "Page of RT-2"},
		{"UPnP points to somebody else", elsewhere + "/desc.xml", "/", "Page of RT-2"},
		{"UPnP points to a file", "file:///c:/x", "/", "Page of RT-2"},
		{"the page sends us away", "", "/away", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := askRouter(t.Context(), fakeRouter(t, tt.location), s.URL+tt.page); got != tt.want {
				t.Errorf("%q, want %q", got, tt.want)
			}
		})
	}
}

func TestRouterRemembers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, asked, name, fail := NewRouter(t.Context()), 0, "RT-1", error(nil)
		r.lookUp = func(context.Context, string) (string, error) { asked++; return name, fail }
		addr := netip.MustParseAddr("192.0.2.1")
		expect := func(what, network, want string, times int) {
			t.Helper()
			r.Model(addr, network)
			synctest.Wait()
			if got := r.Model(addr, network); got != want || asked != times {
				t.Errorf("%s: %q after %d questions, want %q after %d", what, got, asked, want, times)
			}
		}
		expect("first", "home", "RT-1", 1)
		time.Sleep(30 * time.Minute)
		expect("it isn't asked all the time", "home", "RT-1", 1)
		name = "RT-2"
		expect("another network whose router has the same address", "cafe", "RT-2", 2)
		time.Sleep(2 * time.Hour)
		name = "RT-3"
		expect("a new router with the old address", "cafe", "RT-3", 3)
		fail = errors.New("a VPN is in the way")
		expect("no answer", "other", "", 4)
		fail = nil
		time.Sleep(6 * time.Minute)
		expect("tried again", "other", "RT-3", 5)
		fail = errors.New("the answer got lost")
		time.Sleep(2 * time.Hour)
		expect("one lost answer doesn't take the name away", "other", "RT-3", 6)
		fail = nil
		if got := r.Model(netip.Addr{}, ""); got != "" || asked != 6 {
			t.Errorf("without a router: %q after %d", got, asked)
		}
	})
}

// Without a name it's an error, so it's asked again soon: the answer with the
// name in it could have been lost.
func TestAskRouterWithoutAName(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<title>Login</title>") }))
	page := s.URL + "/"
	if got, err := askRouter(t.Context(), fakeRouter(t, ""), page); err == nil {
		t.Errorf("%q and no error from a page that only says Login", got)
	}
	s.Close()
	if _, err := askRouter(t.Context(), fakeRouter(t, ""), page); err == nil {
		t.Error("nobody there, but no error")
	}
}

func TestDescriptionAsksTwice(t *testing.T) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	go func() {
		buf := make([]byte, 2000)
		_, _, _ = c.ReadFrom(buf) // The first question gets lost.
		if _, from, err := c.ReadFrom(buf); err == nil {
			_, _ = c.WriteTo([]byte("HTTP/1.1 200 OK\r\nLocation: http://192.0.2.1/d.xml\r\n\r\n"), from)
		}
	}()
	if got := description(t.Context(), netip.MustParseAddrPort(c.LocalAddr().String())); got != "http://192.0.2.1/d.xml" {
		t.Errorf("%q", got)
	}
}
