package status

import (
	"context"
	"log/slog"
	"time"

	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/dns"
	"github.com/aL3xyy/crayonkat/internal/fusion"
	"github.com/aL3xyy/crayonkat/internal/tunnel"
)

// Quick is the dashboard's switches without the pages, for the menu of the
// icon next to the clock. It goes by the same rules as they do.
type Quick struct{ a *admin }

// QuickItem is one line of that menu.
type QuickItem struct {
	Label  string
	On     bool
	Choice bool // One of several, so it gets a dot and not a check mark.
	Gray   bool // Can't be clicked.
	Line   bool // Only a line between others.
	Items  []QuickItem
	Page   string       // It opens this page instead of doing something.
	Do     func() error // What a click does. Hand the item to Run.
	Then   func() Said  // How it went, for what goes on after Do. Can be nil.
	Shown  string       // The page that has to load again to show it, or empty.
}

// Said is what to tell someone after a click. Empty means that nothing has to
// be said.
type Said struct {
	Title, Text string
	Busy        bool // Not done yet.
	Bad         bool
}

// NewQuick takes the same options as Handler.
func NewQuick(opts Options) *Quick { return &Quick{newAdmin(nil, opts)} }

// Menu is what there is to switch right now. It can be empty.
func (q *Quick) Menu() []QuickItem {
	a := q.a
	var items []QuickItem
	if a.dns != nil {
		items = append(items, q.dnsItems()...)
	}
	if a.fusion != nil {
		if s := a.fusion.Status(); s.Supported {
			on := s.State != fusion.Off
			items = append(items, QuickItem{Label: "Net Fusion", On: on, Do: func() error { return a.setFusion(!on) }, Then: q.fusionSaid})
		}
	}
	if a.connection != nil && a.connection.CanPing() {
		on := a.connection.Status().On
		items = append(items, QuickItem{Label: "Connection monitoring", On: on, Do: func() error { return a.connection.SetOn(!on) }, Shown: "/admin/connection"})
	}
	if a.alerts != nil {
		s := a.alerts.Settings()
		it := QuickItem{Label: "Alerts", On: s.Channel != "" && !s.Paused, Gray: a.alerts.FromEnv}
		if s.Channel == "" {
			it.Label, it.Page = "Alerts…", "/admin/alerts"
		} else {
			it.Shown = "/admin/alerts"
			it.Do = func() error {
				return a.alerts.Update(func(s *alert.Settings) { s.Paused = it.On && s.Channel != "" })
			}
		}
		items = append(items, it)
	}
	return items
}

func (q *Quick) dnsItems() []QuickItem {
	a := q.a
	v := a.dnsNow(nil)
	accepted, connecting := true, false
	if a.tunnel != nil {
		s := a.tunnel.Status()
		accepted, connecting = s.Accepted, s.State == tunnel.Connecting
	}
	modes := QuickItem{Label: "Protection"}
	for _, m := range v.Modes {
		it := QuickItem{Label: m.Name, On: m.On, Choice: true, Gray: m.Locked || v.Busy}
		if m.ID == string(dns.Off) && connecting {
			it.Gray = false // That's how to stop it.
		}
		if _, all := tunnelModes[tunnel.Mode(m.ID)]; all && !accepted {
			it.Label, it.Page = it.Label+"…", "/admin/dns" // The terms are there.
		} else {
			it.Do, it.Then, it.Shown = func() error { return a.setMode(m.ID, false) }, q.modeSaid, "/admin/dns"
		}
		if m.On {
			modes.Label += ": " + m.Name
		}
		modes.Items = append(modes.Items, it)
	}
	list := QuickItem{Label: "DNS server"}
	for _, r := range v.Rows {
		if r.On {
			list.Label += ": " + r.Name
		}
		list.Items = append(list.Items, QuickItem{Label: r.Name, On: r.On, Choice: true, Gray: v.Busy || v.Locked != "",
			Do: func() error { return a.setDNS(r.ID) }, Then: q.dnsSaid, Shown: "/admin/dns"})
	}
	items := []QuickItem{{Label: v.Head, Gray: true}, {Line: true}}
	for _, it := range []QuickItem{modes, list} {
		if len(it.Items) > 0 {
			items = append(items, it)
		}
	}
	return items
}

// modeSaid is about the protection. When something went wrong, the title still
// says how it is now: on the way from the tunnel to DNS only, the tunnel is off
// already when someone clicks No.
func (q *Quick) modeSaid() Said {
	v, s := q.a.dnsNow(nil), q.a.dns.Status()
	if s.Err == nil && q.a.tunnel != nil {
		s.Err = q.a.tunnel.Status().Err
	}
	return saidOf(v, s)
}

// dnsSaid is only about the DNS server. The local proxy can be on at the same
// time, and its headline would say nothing about it.
func (q *Quick) dnsSaid() Said {
	s := q.a.dns.Status()
	return saidOf(toDNSView(s, nil), s)
}

func saidOf(v dnsView, s dns.Status) Said {
	switch {
	case v.Busy:
		return Said{Busy: true}
	case s.Err != nil:
		return Said{Title: v.Head, Text: fusionSays(s.Err), Bad: true}
	case s.Note != "":
		return Said{Title: v.Head, Text: s.Note}
	}
	return Said{Title: v.Head, Text: v.Sub}
}

func (q *Quick) fusionSaid() Said {
	s := q.a.fusion.Status()
	said := Said{Title: "Net Fusion is off", Text: "Your PC uses its normal connection."}
	switch s.State {
	case fusion.Asking, fusion.Starting:
		return Said{Busy: true}
	case fusion.On, fusion.Paused:
		said.Title, said.Text = fusionText(s)
	}
	if s.Err != nil {
		said.Text, said.Bad = fusionSays(s.Err), true
	}
	return said
}

// Run does what a click on it asks for, and returns once that's done. Windows
// may ask for permission in between, so it can take a while.
func (q *Quick) Run(ctx context.Context, it QuickItem) Said {
	if it.Do == nil {
		return Said{}
	}
	if err := it.Do(); err != nil {
		slog.Warn("switch from the tray", "what", it.Label, "err", err)
		return Said{Title: "Your change wasn't made", Text: fusionSays(err), Bad: true}
	}
	if it.Then == nil {
		return Said{}
	}
	// Twice in a row, because after the tunnel ends the DNS can still change,
	// and between the two it looks like all is done.
	for calm := 0; ; {
		said := it.Then()
		if calm++; said.Busy {
			calm = 0
		}
		if calm == 2 {
			return said
		}
		select {
		case <-ctx.Done():
			return Said{}
		case <-time.After(200 * time.Millisecond):
		}
	}
}
