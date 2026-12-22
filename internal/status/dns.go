package status

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/aL3xyy/crayonkat/internal/dns"
)

// dnsView is the DNS section of the settings.
type dnsView struct {
	Rows    []dnsRowView
	Card    string
	Busy    bool
	Locked  string // Why it can't be changed here.
	Changed bool
	Before  string // What Reset goes back to.
	Said    string // What went wrong.
	Timed   bool
}

type dnsRowView struct {
	ID, Name, About string
	On, Fastest     bool
	Time            string // Empty before the first comparison.
}

func toDNSView(s dns.Status, err error) dnsView {
	v := dnsView{Card: s.Card, Busy: s.Busy, Changed: s.Changed, Before: s.Before, Locked: fusionSays(s.Locked)}
	if err == nil {
		err = s.Err
	}
	v.Said = fusionSays(err)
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

func (a *admin) dnsPart(w http.ResponseWriter, _ *http.Request) { a.showDNS(w, nil) }

// showDNS draws the section. err is why the last click did nothing.
func (a *admin) showDNS(w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	render(w, "dns-part", toDNSView(a.dns.Status(), err), http.StatusOK)
}

func (a *admin) pickDNS(w http.ResponseWriter, r *http.Request) {
	a.showDNS(w, a.dns.Pick(r.PostFormValue("pick")))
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
