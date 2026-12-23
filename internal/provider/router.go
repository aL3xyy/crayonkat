package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Router knows what the router at home calls itself. Only the router is asked,
// once an hour while the page is open, and without a password.
type Router struct{ memory }

// NewRouter returns a Router that asks when somebody wants to know.
func NewRouter(ctx context.Context) *Router {
	return &Router{memory{ctx: ctx, about: "the router's name", keep: time.Hour, retry: 5 * time.Minute, lookUp: func(ctx context.Context, network string) (string, error) {
		at, _, _ := strings.Cut(network, " ")
		addr, err := netip.ParseAddr(at)
		if err != nil {
			return "", nil
		}
		return askRouter(ctx, netip.AddrPortFrom(addr, 1900), "http://"+addr.String()+"/")
	}}}
}

// Model returns the name, empty if it isn't known. It never waits. network is
// what else changes with the network, because many routers have the same address.
func (r *Router) Model(addr netip.Addr, network string) string {
	if !addr.IsValid() {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.get(addr.String() + " " + network)
}

// askRouter tries UPnP first, where the model has a place of its own. Many have
// that off, and then the title of the router's page often says it. No name is an
// error, because the answer with it could have been lost.
func askRouter(ctx context.Context, upnp netip.AddrPort, page string) (string, error) {
	client := onlyAt(upnp.Addr())
	if from := description(ctx, upnp); from != "" {
		if data, err := get(ctx, client, from); err == nil {
			if name := model(data); name != "" {
				return name, nil
			}
		}
	}
	data, err := get(ctx, client, page)
	if err != nil {
		return "", err
	}
	if name := title(data); name != "" {
		return name, nil
	}
	return "", errors.New("it doesn't say")
}

// onlyAt never connects to anybody but addr. On a WiFi in a café, the router
// belongs to a stranger who could send us anywhere.
func onlyAt(addr netip.Addr) *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, to string) (net.Conn, error) {
		if ap, err := netip.ParseAddrPort(to); err != nil || ap.Addr() != addr {
			return nil, errors.New("not the router")
		}
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, to)
	}}}
}

// description asks over UPnP where the router describes itself, "" if it doesn't.
func description(ctx context.Context, router netip.AddrPort) string {
	c, err := (&net.Dialer{}).DialContext(ctx, "udp", router.String())
	if err != nil {
		return ""
	}
	defer c.Close()
	const question = "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: upnp:rootdevice\r\n\r\n"
	buf, n := make([]byte, 4<<10), 0
	for range 2 { // UDP doesn't notice when something gets lost.
		if _, err := io.WriteString(c, question); err != nil {
			return ""
		}
		_ = c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
		if n, err = c.Read(buf); err == nil {
			break
		}
	}
	if err != nil {
		return ""
	}
	res, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(buf[:n])), nil)
	if err != nil {
		return ""
	}
	return res.Header.Get("Location")
}

var titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func title(page []byte) string {
	found := titleTag.FindSubmatch(page)
	if found == nil {
		return ""
	}
	return tidy(html.UnescapeString(string(found[1])))
}

// version is a number like 1.0 or v2, which says nothing about the model.
var version = regexp.MustCompile(`^[vV]?\d{1,2}(\.\d+)*$`)

func model(description []byte) string {
	var about struct {
		Device struct {
			Maker  string `xml:"manufacturer"`
			Name   string `xml:"modelName"`
			Number string `xml:"modelNumber"`
		} `xml:"device"`
	}
	if xml.Unmarshal(description, &about) != nil {
		return ""
	}
	d := about.Device
	name := tidy(d.Name)
	if name == "" && !version.MatchString(strings.TrimSpace(d.Number)) {
		name = tidy(d.Name + " " + d.Number) // Some only say "Router" and a number.
	}
	if name == "" {
		return ""
	}
	maker := strings.Fields(tidy(d.Maker))
	for i, w := range maker {
		if w = strings.ToLower(strings.Trim(w, ".,()")); i > 0 && (w == "co" || slices.Contains(companyWords, w)) {
			maker = maker[:i]
			break
		}
	}
	if len(maker) == 0 || strings.HasPrefix(strings.ToLower(name), strings.ToLower(maker[0])) {
		return name
	}
	return tidy(strings.Join(maker, " ") + " " + name)
}

// saysNothing are words that name no router. "Login" isn't one.
var saysNothing = strings.Fields("a the of to your my please wait log in login sign page home index main menu welcome router gateway modem device internet web server " +
	"admin administration administrator management manager configuration config setup settings console interface user ui portal status system wireless wifi wi-fi " +
	"lan wan upnp igd untitled document loading redirect redirecting error unauthorized forbidden not found 400 401 403 404 500 " +
	"continue required enter password username sign-in secure access anmelden anmeldung willkommen bitte passwort iniciar sesión inicio acceso bienvenido " +
	"connexion se connecter bienvenue accedi accesso benvenuto entrar iniciar bem-vindo inloggen logowanie вход 登录 登入 ログイン 로그인")

// tidy makes a name out of what a router says, "" if there's none in it.
func tidy(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	words := strings.Fields(name)
	if strings.Contains(name, "://") || !slices.ContainsFunc(words, func(w string) bool {
		w = strings.ToLower(strings.Trim(w, ".,:;|-–!()"))
		return w != "" && !slices.Contains(saysNothing, w)
	}) {
		return ""
	}
	name = strings.Trim(strings.Join(words, " "), " .,:;|-–")
	if r := []rune(name); len(r) > 40 {
		name = strings.TrimSpace(string(r[:40])) + "…"
	}
	return name
}
