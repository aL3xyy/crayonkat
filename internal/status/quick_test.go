package status

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/dns"
	"github.com/aL3xyy/crayonkat/internal/fusion"
	"github.com/aL3xyy/crayonkat/internal/tunnel"
)

// quickFusion is a Net Fusion that remembers what it was told.
type quickFusion struct {
	fakeFusion
	status fusion.Status
	told   []bool
	err    error
}

func (f *quickFusion) Status() fusion.Status { return f.status }
func (f *quickFusion) SetOn(on bool) error   { f.told = append(f.told, on); return f.err }

// find returns the item whose label starts with this, also in a submenu.
func find(t *testing.T, items []QuickItem, label string) QuickItem {
	t.Helper()
	var look func([]QuickItem) *QuickItem
	look = func(items []QuickItem) *QuickItem {
		for _, it := range items {
			if strings.HasPrefix(it.Label, label) {
				return &it
			}
			if in := look(it.Items); in != nil {
				return in
			}
		}
		return nil
	}
	if it := look(items); it != nil {
		return *it
	}
	t.Fatalf("no %q in %+v", label, items)
	return QuickItem{}
}

func allModes() dns.Status {
	return dns.Status{Mode: dns.OnlyHTTPS, Modes: []dns.Mode{dns.Off, dns.OnlyHTTPS, dns.OnlyTLS}, Choices: []dns.Choice{
		{ID: dns.Auto, Name: "Automatic"}, {ID: "cloudflare", Name: "Cloudflare", On: true}}}
}

func TestQuickMenu(t *testing.T) {
	d, tu, f, c := &fakeDNS{status: allModes()}, &fakeTunnel{status: tunnel.Status{State: tunnel.Off, Accepted: true}}, &quickFusion{status: fusion.Status{Supported: true, State: fusion.Paused}}, &fakeConnection{}
	c.status.On = true
	q := NewQuick(Options{DNS: d, Tunnel: tu, Fusion: f, Connection: c, Alerts: newTestControl(t, "")})
	menu := q.Menu()
	for label, on := range map[string]bool{"DNS only (HTTPS)": true, "DNS only (TLS)": false, "Traffic only": false, "Cloudflare": true, "Automatic": false, "Net Fusion": true, "Connection monitoring": true, "Alerts": false} {
		if it := find(t, menu, label); it.On != on || it.Gray {
			t.Errorf("%s: %+v", label, it)
		}
	}
	if menu[0].Label != "Your encrypted DNS goes through Cloudflare" || !menu[0].Gray {
		t.Errorf("first is %+v", menu[0])
	}
	find(t, menu, "Protection: DNS only (HTTPS)")
	find(t, menu, "DNS server: Cloudflare")
	// Without a channel there's nothing to turn on, so it opens the page.
	if it := find(t, menu, "Alerts"); it.Page != "/admin/alerts" {
		t.Errorf("alerts: %+v", it)
	}

	// Our tunnel: another mode is fine, another DNS isn't.
	tu.status = tunnel.Status{State: tunnel.On, Mode: tunnel.AllUDP, Accepted: true}
	menu = q.Menu()
	if find(t, menu, "Traffic only").Gray || !find(t, menu, "Traffic and DNS (UDP)").On || find(t, menu, "DNS only (HTTPS)").On || !find(t, menu, "Automatic").Gray {
		t.Errorf("with the tunnel on: %+v", menu)
	}
	// Nothing to click while it's changing, except Off, which ends it.
	tu.status.State = tunnel.Connecting
	menu = q.Menu()
	if !find(t, menu, "Traffic only").Gray || find(t, menu, "Off").Gray {
		t.Errorf("while connecting: %+v", menu)
	}
	// Someone who never agreed to the terms reads them first.
	tu.status = tunnel.Status{State: tunnel.Off}
	if it := find(t, q.Menu(), "Traffic only"); it.Page != "/admin/dns" || it.Do != nil {
		t.Errorf("without the terms: %+v", it)
	}

	// Where nothing of it works, there's no menu.
	if got := NewQuick(Options{}).Menu(); len(got) != 0 {
		t.Errorf("menu = %+v", got)
	}
}

func TestQuickRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, tu := &fakeDNS{status: allModes()}, &fakeTunnel{status: tunnel.Status{State: tunnel.Off, Accepted: true}}
		f, c := &quickFusion{status: fusion.Status{Supported: true, State: fusion.Off}}, &fakeConnection{}
		q := NewQuick(Options{DNS: d, Tunnel: tu, Fusion: f, Connection: c})
		run := func(label string) Said { return q.Run(t.Context(), find(t, q.Menu(), label)) }

		run("DNS only (TLS)")
		run("Automatic")
		if d.mode != dns.OnlyTLS || d.picked != dns.Auto {
			t.Errorf("mode %q, picked %q", d.mode, d.picked)
		}
		// It waits for the result, and says what went wrong.
		// From the tunnel to DNS only: the tunnel is off by then, so it mustn't
		// sound like everything stayed as it was.
		d.status.Busy, d.status.Mode = true, dns.Off
		it, asked := find(t, q.Menu(), "Off"), 0
		then := it.Then
		it.Do = func() error { return nil }
		it.Then = func() Said {
			if asked++; asked == 10 {
				d.status.Busy, d.status.Err = false, dns.ErrDeclined
			}
			return then()
		}
		if got := q.Run(t.Context(), it); !got.Bad || !strings.HasPrefix(got.Text, "Windows needs your permission") || got.Title != "Your DNS goes through Cloudflare" {
			t.Errorf("said %+v after %d", got, asked)
		}
		d.status.Err = nil
		d.err = errors.New("no such thing")
		if got := run("DNS only (HTTPS)"); !got.Bad || got.Text != "No such thing." {
			t.Errorf("said %+v", got)
		}
		d.err = nil

		run("Net Fusion")
		if !slices.Equal(f.told, []bool{true}) {
			t.Errorf("told %v", f.told)
		}
		f.err = fusion.ErrOneLink
		if got := run("Net Fusion"); !got.Bad || !strings.Contains(got.Text, "only one connection") {
			t.Errorf("said %+v", got)
		}
		// The page refuses this too: only one of them can send the traffic.
		f.told, tu.status = nil, tunnel.Status{State: tunnel.On, Mode: tunnel.AllUDP, Accepted: true}
		if got := run("Net Fusion"); !got.Bad || !strings.Contains(got.Text, "Off first") || len(f.told) > 0 {
			t.Errorf("said %+v, told %v", got, f.told)
		}

		// The local proxy leaves the DNS alone, so the message is about the DNS.
		tu.status = tunnel.Status{State: tunnel.On, Mode: tunnel.Proxy, Accepted: true}
		if got := run("Automatic"); got.Title != "Your DNS goes through Cloudflare" {
			t.Errorf("said %+v", got)
		}

		run("Connection monitoring")
		if !c.status.On {
			t.Error("the measuring didn't start")
		}

		// CrayonKat stops: it doesn't wait on.
		tu.status.State = tunnel.Connecting
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if got := q.Run(ctx, find(t, q.Menu(), "Off")); got != (Said{}) {
			t.Errorf("said %+v", got)
		}
	})
}

func TestQuickAlerts(t *testing.T) {
	control := newTestControl(t, "")
	if err := control.Update(func(s *alert.Settings) {
		s.Channel, s.Discord.Webhook = alert.OnDiscord, "https://discord.com/api/webhooks/123/abc"
	}); err != nil {
		t.Fatal(err)
	}
	q := NewQuick(Options{Alerts: control})
	for _, on := range []bool{true, false, true} {
		it := find(t, q.Menu(), "Alerts")
		if it.On != on || control.Settings().Paused == on {
			t.Errorf("want on %t: %+v", on, it)
		}
		q.Run(t.Context(), it)
	}
	control.FromEnv = true
	if !find(t, q.Menu(), "Alerts").Gray {
		t.Error("the page can't pause these either")
	}
}
