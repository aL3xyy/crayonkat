package status

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/dns"
	"github.com/aL3xyy/crayonkat/internal/tunnel"
)

// dnsPage is the whole page.
type dnsPage struct {
	Nav       nav
	Cat       template.HTML
	Supported bool
	Part      dnsView
	Form      dnsForm
}

// dnsView is what changes on it.
type dnsView struct {
	Head, Sub string
	Modes     []dnsModeView
	Rows      []dnsRowView
	Card      string
	Busy      bool
	Doing     string // What it's waiting for, in words.
	Locked    string // Why it can't be changed here.
	Changed   bool
	Before    string // What Reset goes back to.
	Said      string // What went wrong.
	Ask       string // The mode that needs a yes to Cloudflare's terms.
	Timed     bool
	Traffic   bool // There are modes for the whole traffic, not only the DNS.
}

type dnsRowView struct {
	ID, Name, About string
	Addr            string
	Notes           []string // To know before picking it.
	On, Fastest     bool
	Saved           bool   // It can be removed.
	Time            string // Empty before the first comparison.
}

// dnsModeView is one mode to pick.
type dnsModeView struct {
	ID, Name, About string
	On, Locked      bool
}

var dnsModes = map[dns.Mode][2]string{
	dns.Off:       {"Off", "Uses normal DNS. Your provider can see which sites you look up"},
	dns.OnlyHTTPS: {"DNS only (HTTPS)", "Works on most networks"},
	dns.OnlyTLS:   {"DNS only (TLS)", "Some networks block this"},
}

// The names are the WARP app's, because people know them from there.
var tunnelModes = map[tunnel.Mode][2]string{
	tunnel.AllUDP:      {"Traffic and DNS (UDP)", "UDP is the usual choice"},
	tunnel.AllTLS:      {"Traffic and DNS (TLS)", "Your lookups are encrypted twice"},
	tunnel.AllHTTPS:    {"Traffic and DNS (HTTPS)", "Your lookups are encrypted twice"},
	tunnel.TrafficOnly: {"Traffic only", "Encrypts your traffic and sends it through Cloudflare. Your DNS doesn't change"},
	tunnel.Proxy:       {"Local proxy", "Only for apps that use the proxy " + tunnel.ProxyAddr + " (SOCKS5 or HTTP)"},
}

// tunnelText is the headline while the tunnel does something.
func tunnelText(s tunnel.Status) (head, sub string) {
	switch {
	case s.State == tunnel.Connecting:
		return "Connecting to Cloudflare", "This takes a few seconds."
	case s.State == tunnel.Stopping:
		return "Going back to your normal connection", "This takes a few seconds."
	case s.Quiet:
		return "Cloudflare isn't responding", "CrayonKat keeps trying. Choose Off to use your normal connection."
	case s.Mode == tunnel.Proxy:
		return "The local proxy is on", "In an app, set the proxy to " + tunnel.ProxyAddr + " (SOCKS5 or HTTP). All other apps use your normal connection."
	case s.Mode == tunnel.TrafficOnly:
		return "Your traffic goes through Cloudflare", "Your provider can't see where your traffic goes. It may still see which sites you look up, because your DNS didn't change."
	}
	return "Your traffic goes through Cloudflare", "Your provider can't see which sites you open or look up."
}

// addTunnel puts the tunnel's part over what the DNS says.
func (v *dnsView) addTunnel(d dns.Status, s tunnel.Status) {
	on := s.State != tunnel.Off
	busy := s.State == tunnel.Connecting || s.State == tunnel.Stopping
	if on {
		v.Head, v.Sub = tunnelText(s)
		for i := range v.Modes {
			v.Modes[i].On = false
		}
	}
	// Our own tunnel looks like a VPN to the DNS part. Someone else's locks
	// everything but the proxy.
	ours := on && s.Mode != tunnel.Proxy
	if ours {
		v.Locked = "To choose another DNS server, set Protection to Off first."
		for i := range v.Modes {
			v.Modes[i].Locked = false
		}
	}
	v.Traffic = true
	for _, m := range tunnel.Modes {
		v.Modes = append(v.Modes, dnsModeView{ID: string(m), Name: tunnelModes[m][0], About: tunnelModes[m][1], On: on && s.Mode == m,
			Locked: !ours && m != tunnel.Proxy && (errors.Is(d.Locked, dns.ErrTunnel) || errors.Is(d.Locked, dns.ErrWarp))})
	}
	if s.Err != nil && v.Said == "" {
		v.Said = fusionSays(s.Err)
	}
	if busy {
		v.Busy = true
	}
	if s.State == tunnel.Connecting && s.Mode != tunnel.Proxy {
		v.Doing = "If Windows asks, click Yes. This lets CrayonKat change where your traffic goes."
	}
}

// tunnelOn is true while the traffic of the whole PC goes through the tunnel, or
// is about to.
func (a *admin) tunnelOn() bool {
	if a.tunnel == nil {
		return false
	}
	s := a.tunnel.Status()
	return s.State != tunnel.Off && s.Mode != tunnel.Proxy
}

// known is for the ones with a logo and a color.
func known(id string) bool { return id == "cloudflare" || id == "google" || id == "quad9" }

// dnsText is the headline and what's under it.
func dnsText(s dns.Status) (head, sub string) {
	switch {
	case s.Locked != nil:
		return "Your DNS can't be changed right now", fusionSays(s.Locked)
	}
	// One that someone saved has a name we don't know anything about.
	to := ""
	for _, c := range s.Choices {
		if c.On && known(c.ID) {
			to = " goes through " + c.Name
		}
	}
	if s.Mode == dns.Off {
		const how = "our provider can see which sites you look up. To hide them, choose DNS only or Traffic and DNS."
		if to != "" {
			return "Your DNS" + to, "It isn't encrypted, so y" + how
		}
		return "Your DNS isn't encrypted", "Y" + how
	}
	if to != "" {
		return "Your encrypted DNS" + to, "Your provider can't read which sites you look up."
	}
	return "Your DNS is encrypted", "Your provider can't read which sites you look up."
}

var dnsDoing = map[dns.Step]string{
	dns.Trying: "Checking that it works on this network…",
	dns.Asking: "Click Yes in the window that opened. Windows needs your permission for this.",
}

func toDNSView(s dns.Status, err error) dnsView {
	v := dnsView{Card: s.Card, Busy: s.Busy, Doing: dnsDoing[s.Doing], Changed: s.Changed, Before: s.Before, Locked: fusionSays(s.Locked)}
	if err == nil {
		err = s.Err
	}
	v.Said = fusionSays(err)
	if v.Said == "" {
		v.Said = s.Note
	}
	v.Head, v.Sub = dnsText(s)
	for _, m := range s.Modes {
		v.Modes = append(v.Modes, dnsModeView{ID: string(m), Name: dnsModes[m][0], About: dnsModes[m][1], On: m == s.Mode, Locked: s.Locked != nil})
	}
	for _, c := range s.Choices {
		r := dnsRowView{ID: c.ID, Name: c.Name, About: c.About, On: c.On, Fastest: c.Fastest, Saved: c.Saved}
		if len(c.Addrs) > 0 && c.ID != dns.Auto {
			r.Addr = c.Addrs[0].String()
		}
		if c.Saved {
			r.Notes = savedNotes(c, s.Mode)
		}
		if c.Timed {
			v.Timed, r.Time = true, "No answer"
			if c.Time > 0 {
				r.Time = shortTime(c.Time)
			}
		}
		v.Rows = append(v.Rows, r)
	}
	return v
}

func (a *admin) dnsPage(w http.ResponseWriter, r *http.Request) {
	p := dnsPage{Nav: a.nav(r, "dns"), Cat: a.menu.cat(drawing), Supported: a.dns != nil}
	p.Part.Head, p.Part.Sub = "CrayonKat can't change the DNS on this system", "This page only works on Windows for now."
	if a.dns != nil {
		p.Part = a.dnsNow(nil)
		p.Form = toDNSForm(dns.Typed{}, nil)
	}
	render(w, "dns", p, http.StatusOK)
}

func (a *admin) dnsPart(w http.ResponseWriter, _ *http.Request) { a.showDNS(w, nil) }

// showDNS draws what changes. err is why the last click did nothing.
func (a *admin) showDNS(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	render(w, "dns-part", a.dnsNow(err), http.StatusOK)
}

func (a *admin) dnsNow(err error) dnsView {
	d := a.dns.Status()
	if a.tunnel == nil {
		return toDNSView(d, err)
	}
	t := a.tunnel.Status()
	v := toDNSView(d, err)
	v.addTunnel(d, t)
	return v
}

func (a *admin) pickDNS(w http.ResponseWriter, r *http.Request) {
	if mode := r.PostFormValue("mode"); mode != "" {
		a.pickMode(w, mode, r.PostFormValue("accept") == "1")
		return
	}
	a.showDNS(w, a.setDNS(r.PostFormValue("pick")))
}

func (a *admin) setDNS(id string) error {
	if a.tunnelOn() {
		return dns.ErrTunnel
	}
	a.forgetTunnel()
	return a.dns.Pick(id)
}

// forgetTunnel takes the tunnel's last error off the page.
func (a *admin) forgetTunnel() {
	if a.tunnel != nil {
		a.tunnel.Forget()
	}
}

func (a *admin) pickMode(w http.ResponseWriter, mode string, accept bool) {
	err := a.setMode(mode, accept)
	if errors.Is(err, tunnel.ErrTerms) {
		v := a.dnsNow(nil)
		v.Ask = mode
		w.Header().Set("Cache-Control", "no-store")
		render(w, "dns-part", v, http.StatusOK)
		return
	}
	a.showDNS(w, err)
}

// setMode is for the modes of the DNS and of the tunnel. accept is a yes to
// Cloudflare's terms.
func (a *admin) setMode(mode string, accept bool) error {
	m := tunnel.Mode(mode)
	switch _, ok := tunnelModes[m]; {
	case ok && a.tunnel != nil:
		a.dns.Forget() // What went wrong there is old now.
		return a.tunnel.SetMode(m, accept)
	case a.tunnel != nil && a.tunnel.Status().State != tunnel.Off:
		a.tunnel.Stop(func() error { return a.dns.SetMode(dns.Mode(mode)) })
		return nil
	}
	a.forgetTunnel()
	return a.dns.SetMode(dns.Mode(mode))
}

func (a *admin) compareDNS(w http.ResponseWriter, r *http.Request) {
	// Before the server's own limit for an answer.
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	err := a.dns.Compare(ctx)
	if err != nil {
		slog.Warn("compare DNS", "err", err)
	}
	a.showDNS(w, err)
}

// savedNotes are what to know before picking a DNS someone typed in.
func savedNotes(c dns.Choice, now dns.Mode) []string {
	var notes []string
	if now != dns.Off {
		notes = append(notes, "Not encrypted")
	}
	if c.Home {
		notes = append(notes, "Only works on the network it belongs to")
	}
	if c.NoIPv6 {
		notes = append(notes, "Has no IPv6 address, so Windows also asks your router")
	}
	return notes
}

// dnsTile is one or more modes that do the same, over different protocols.
type dnsTile struct {
	ID, Name, About string
	On              bool
	Modes           []dnsModeView
}

var dnsTiles = []struct {
	dnsTile
	modes []string
}{
	{dnsTile{ID: "off", Name: "Off", About: "Uses normal DNS. Your provider can see which sites you look up."}, []string{string(dns.Off)}},
	{dnsTile{ID: "dns", Name: "DNS only", About: "Encrypts your website lookups, so your provider can't read them. Your ping in games stays the same."}, []string{string(dns.OnlyHTTPS), string(dns.OnlyTLS)}},
	{dnsTile{ID: "all", Name: "Traffic and DNS", About: "Encrypts everything and sends it through Cloudflare."}, []string{string(tunnel.AllUDP), string(tunnel.AllTLS), string(tunnel.AllHTTPS)}},
	{dnsTile{ID: "traffic", Name: "Traffic only", About: "Encrypts your traffic and sends it through Cloudflare. Your DNS doesn't change."}, []string{string(tunnel.TrafficOnly)}},
	{dnsTile{ID: "proxy", Name: "Local proxy", About: "Only sends the apps you choose through Cloudflare. In each app, set the proxy to " + tunnel.ProxyAddr + " (SOCKS5 or HTTP)."}, []string{string(tunnel.Proxy)}},
}

// Known is whether it has a logo of its own.
func (r dnsRowView) Known() bool { return known(r.ID) }

// Tiles puts the modes there are into their tiles.
func (v dnsView) Tiles() []dnsTile {
	var tiles []dnsTile
	for _, g := range dnsTiles {
		t := g.dnsTile
		for _, m := range v.Modes {
			if slices.Contains(g.modes, m.ID) {
				t.Modes, t.On = append(t.Modes, m), t.On || m.On
			}
		}
		if len(t.Modes) > 0 {
			tiles = append(tiles, t)
		}
	}
	return tiles
}

var brands = strings.NewReplacer(
	"Cloudflare", `<span class="cf">Cloudflare</span>`,
	"Google", `<span class="goog"><i>G</i><i>o</i><i>o</i><i>g</i><i>l</i><i>e</i></span>`,
	"Quad9", `<span class="quad">Quad9</span>`,
)

// colorBrands puts the names of companies in their colors. Only for our own texts.
func colorBrands(s string) template.HTML {
	return template.HTML(brands.Replace(template.HTMLEscapeString(s)))
}

// dnsForm is where someone types in a DNS of their own.
type dnsForm struct {
	Name dnsField
	Rows [][]dnsField
	Said string // What went wrong with all of it.
	New  string // The ID it got.
}

type dnsField struct{ ID, Label, Value, Like, Err string }

func toDNSForm(t dns.Typed, err error) dnsForm {
	var wrong dns.Wrong
	f := dnsForm{}
	if err != nil && !errors.As(err, &wrong) {
		f.Said = fusionSays(err)
	}
	field := func(id, label, value, like string) dnsField {
		v := dnsField{ID: id, Label: label, Value: value, Like: like}
		if why := wrong[id]; why != "" {
			v.Err = fusionSays(errors.New(why))
		}
		return v
	}
	f.Name = field("name", "Name", t.Name, "Home")
	f.Rows = [][]dnsField{
		{field("v4", "IPv4", t.V4, "192.168.1.3"), field("v4b", "Second IPv4 (optional)", t.V4b, "192.168.1.4")},
		{field("v6", "IPv6 (optional)", t.V6, "fd00::3"), field("v6b", "Second IPv6 (optional)", t.V6b, "fd00::4")},
	}
	return f
}

// addDNS answers with the form: empty if it's saved, or with what to change.
func (a *admin) addDNS(w http.ResponseWriter, r *http.Request) {
	t := dns.Typed{Name: r.PostFormValue("name"), V4: r.PostFormValue("v4"), V4b: r.PostFormValue("v4b"), V6: r.PostFormValue("v6"), V6b: r.PostFormValue("v6b")}
	id, err := a.dns.Add(t)
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		render(w, "dns-form", toDNSForm(t, err), http.StatusUnprocessableEntity)
		return
	}
	f := toDNSForm(dns.Typed{}, nil)
	f.New = id
	render(w, "dns-form", f, http.StatusOK)
}

func (a *admin) removeDNS(w http.ResponseWriter, r *http.Request) {
	a.showDNS(w, a.dns.Remove(r.PostFormValue("id")))
}

func (a *admin) clearDNS(w http.ResponseWriter, _ *http.Request) {
	a.forgetTunnel()
	a.showDNS(w, a.dns.ClearCache())
}

// Over is the protocol of a mode that has more than one.
func (m dnsModeView) Over() string {
	_, over, _ := strings.Cut(m.Name, "(")
	return strings.TrimSuffix(over, ")")
}

// Note is about the protocol that's on, or the one a click on the tile takes.
func (t dnsTile) Note() string {
	for _, m := range t.Modes {
		if m.On {
			return m.About
		}
	}
	return t.Modes[0].About
}
