package status

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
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
}

type dnsRowView struct {
	ID, Name, About string
	On, Fastest     bool
	Time            string // Empty before the first comparison.
}

// dnsModeView is one mode to pick.
type dnsModeView struct {
	ID, Name, About string
	On, Locked      bool
}

var dnsModes = map[dns.Mode][2]string{
	dns.Off:       {"Off", "DNS the usual way. Your provider can see which sites you look up"},
	dns.OnlyHTTPS: {"DNS only (HTTPS)", "Your lookups are encrypted. Rarely blocked"},
	dns.OnlyTLS:   {"DNS only (TLS)", "Your lookups are encrypted. Some networks block it"},
}

// The names are the WARP app's, because people know them from there.
var tunnelModes = map[tunnel.Mode][2]string{
	tunnel.AllUDP:      {"Traffic and DNS (UDP)", "Everything goes through Cloudflare, encrypted. The usual choice"},
	tunnel.AllTLS:      {"Traffic and DNS (TLS)", "The same, and your lookups are encrypted over TLS as well"},
	tunnel.AllHTTPS:    {"Traffic and DNS (HTTPS)", "The same, and your lookups are encrypted over HTTPS as well"},
	tunnel.TrafficOnly: {"Traffic only", "Everything goes through Cloudflare, but your DNS stays what it is"},
	tunnel.Proxy:       {"Local proxy", "Only for programs you set to " + tunnel.ProxyAddr + ", over SOCKS5 or HTTP"},
}

// tunnelText is the headline while the tunnel does something.
func tunnelText(s tunnel.Status) (head, sub string) {
	switch {
	case s.State == tunnel.Connecting:
		return "Connecting to Cloudflare", "This takes a few seconds."
	case s.State == tunnel.Stopping:
		return "Going back to your normal connection", "This takes a few seconds."
	case s.Quiet:
		return "Cloudflare doesn't answer right now", "CrayonKat keeps trying. Pick Off to use your normal connection."
	case s.Mode == tunnel.Proxy:
		return "The local proxy is on", "Set a program to " + tunnel.ProxyAddr + ", SOCKS5 or HTTP. Everything else goes the usual way."
	case s.Mode == tunnel.TrafficOnly:
		return "Your traffic goes through Cloudflare", "Your provider can't see which sites you open. It may still see your lookups, because your DNS is the one you had."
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
		v.Locked = "Turn off the mode above to pick another DNS server"
		for i := range v.Modes {
			v.Modes[i].Locked = false
		}
	}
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
		v.Doing = "If Windows asks, click Yes. It needs your OK to send your traffic another way."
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

// dnsText is the headline and what's under it.
func dnsText(s dns.Status) (head, sub string) {
	switch {
	case s.Locked != nil:
		return "Your DNS can't be changed right now", fusionSays(s.Locked)
	case s.Mode == dns.Off:
		return "Your DNS isn't encrypted", "Your provider can see which sites you look up. Pick a mode to change that."
	}
	return "Your DNS is encrypted", "Your provider can't read which sites you look up anymore."
}

var dnsDoing = map[dns.Step]string{
	dns.Trying: "Trying if this network lets it through…",
	dns.Asking: "Click Yes in the window that opened. Windows needs your OK to change it.",
}

func toDNSView(s dns.Status, err error) dnsView {
	v := dnsView{Card: s.Card, Busy: s.Busy, Doing: dnsDoing[s.Doing], Changed: s.Changed, Before: s.Before, Locked: fusionSays(s.Locked)}
	if err == nil {
		err = s.Err
	}
	v.Said = fusionSays(err)
	v.Head, v.Sub = dnsText(s)
	for _, m := range s.Modes {
		v.Modes = append(v.Modes, dnsModeView{ID: string(m), Name: dnsModes[m][0], About: dnsModes[m][1], On: m == s.Mode, Locked: s.Locked != nil})
	}
	for _, c := range s.Choices {
		r := dnsRowView{ID: c.ID, Name: c.Name, About: c.About, On: c.On, Fastest: c.Fastest}
		if len(c.Addrs) > 0 && c.ID != dns.Auto {
			r.About = c.Addrs[0].String()
			if c.About != "" {
				r.About += " · " + c.About
			}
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
	p.Part.Head, p.Part.Sub = "CrayonKat can't change the DNS here", "It works on Windows so far. The rest of CrayonKat works here."
	if a.dns != nil {
		p.Part = a.dnsNow(nil)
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
	if a.tunnelOn() {
		a.showDNS(w, dns.ErrTunnel)
		return
	}
	a.forgetTunnel()
	a.showDNS(w, a.dns.Pick(r.PostFormValue("pick")))
}

// forgetTunnel takes the tunnel's last error off the page.
func (a *admin) forgetTunnel() {
	if a.tunnel != nil {
		a.tunnel.Forget()
	}
}

func (a *admin) pickMode(w http.ResponseWriter, mode string, accept bool) {
	m := tunnel.Mode(mode)
	switch _, ok := tunnelModes[m]; {
	case ok && a.tunnel != nil:
		a.dns.Forget() // What went wrong there is old now.
		err := a.tunnel.SetMode(m, accept)
		if errors.Is(err, tunnel.ErrTerms) {
			v := a.dnsNow(nil)
			v.Ask = mode
			w.Header().Set("Cache-Control", "no-store")
			render(w, "dns-part", v, http.StatusOK)
			return
		}
		a.showDNS(w, err)
	case a.tunnel != nil && a.tunnel.Status().State != tunnel.Off:
		a.tunnel.Stop(func() error { return a.dns.SetMode(dns.Mode(mode)) })
		a.showDNS(w, nil)
	default:
		a.forgetTunnel()
		a.showDNS(w, a.dns.SetMode(dns.Mode(mode)))
	}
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
