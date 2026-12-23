package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/ping"
)

// This file is the checkup on the Connection page: what it says about the
// numbers, and what to do about a bad one.

// checkRow is one part of the result.
type checkRow struct {
	ID, Name string
	State    string // up, degraded, down or waiting
	Word     string
	Value    string
	Before   string // The value last time, empty if it's the first or the same.
	Tip      string // Only if there's something to do.
}

type checkResult struct {
	Lead string
	Note string
	Rows []checkRow // The ones with a problem first.
}

// lastCheckup remembers the values of the last one, to compare after a change
// like another place for the router. Gone after a restart.
type lastCheckup struct {
	mu     sync.Mutex
	values map[string]string
}

// compare fills in Before, and remembers the new values.
func (l *lastCheckup) compare(rows []checkRow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.values == nil {
		l.values = map[string]string{}
	}
	for i, r := range rows {
		if old := l.values[r.ID]; old != r.Value {
			rows[i].Before = old
		}
		if r.Value != "" {
			l.values[r.ID] = r.Value
		}
	}
}

// Limits for the checkup. Starting points, like the ones for the boxes.
const (
	slowCable = 100_000_000 // Bits per second. A gigabit cable with a broken wire falls back to this.
	slowWiFi  = 50_000_000
	slowDNS   = 100 * time.Millisecond
	// dnsWorse is how much slower than Cloudflare's it has to be to say so.
	dnsWorse = 30 * time.Millisecond
)

func checkupView(c connection.Checkup) checkResult {
	var rows []checkRow
	if c.Link != "" && c.Speed > 0 {
		r := checkRow{ID: "link", Name: "WiFi speed", State: "up", Word: "Good", Value: speedText(float64(c.Speed))}
		switch {
		case c.Link == ping.Cable:
			r.Name = "Network cable"
			if c.Speed <= slowCable {
				r.State, r.Word = "degraded", "Slow"
				r.Tip = "Most cables and ports support 1 Gbps. An old or damaged cable is the usual reason, so try another one. If your router only has slow ports, this is normal."
			}
		case c.Speed < slowWiFi:
			r.State, r.Word = "degraded", "Weak"
			r.Tip = "The signal is weak here. Move closer to the router, or use a cable."
		}
		rows = append(rows, r)
	}
	home := "Your router is responding slowly or not at all. Move closer to it, or use a cable."
	if c.Link == ping.Cable {
		home = "Your router is responding slowly or not at all. Restart it, and try another cable."
	}
	away := "Your router works well, but the connection beyond it has problems. The cause is your provider, or another device that uses a lot of data."
	switch c.Router.State {
	case connection.Good:
	case connection.Unstable, connection.Bad:
		away = "Fix the problem with your router first, because it also affects this result."
	default:
		away = "Your router can't be measured, so the cause could be your home network or your provider."
	}
	rows = append(rows, placeRow("router", "Your router", c.Router, home), placeRow("internet", "Internet", c.Internet, away), dnsRow(c), busyRow(c))
	rows = slices.DeleteFunc(rows, func(r checkRow) bool { return r.ID == "" })

	problems := 0
	for _, r := range rows {
		if r.State == "degraded" || r.State == "down" {
			problems++
		}
	}
	slices.SortStableFunc(rows, func(a, b checkRow) int { return worst[a.State] - worst[b.State] })
	res := checkResult{Lead: "Everything looks good", Note: "You don't need to fix anything right now.", Rows: rows}
	switch {
	case c.Internet.Numbers.Average == 0 && c.Internet.State != connection.None:
		res.Lead, res.Note = "The internet didn't answer", "If websites still open, your network probably blocks pings."
	case problems == 1:
		res.Lead, res.Note = "1 problem found", "It's at the top of the list."
	case problems > 1:
		res.Lead, res.Note = fmt.Sprintf("%d problems found", problems), "They're at the top of the list."
	}
	return res
}

var worst = map[string]int{"down": 0, "degraded": 1, "waiting": 2, "up": 3}

func placeRow(id, name string, b connection.Box, tip string) checkRow {
	if b.State == connection.None {
		return checkRow{}
	}
	h := toHop(id, name, b)
	r := checkRow{ID: id, Name: name, State: h.State, Word: h.Word}
	if h.Measured {
		r.Value = fmt.Sprintf("%s, jitter %s, packet loss %s", h.Ping, h.Jitter, h.Loss)
	}
	if r.State == "degraded" || r.State == "down" {
		r.Tip = tip
	}
	return r
}

func dnsRow(c connection.Checkup) checkRow {
	r := checkRow{ID: "dns", Name: "Finding websites (DNS)", State: "up", Word: "Good", Value: shortTime(c.DNS)}
	switch {
	case c.DNS == 0 && c.OtherDNS == 0:
		// Both silent: more likely blocked, or no internet at all.
		r.State, r.Word, r.Value = "waiting", "No answer", ""
	case c.DNS == 0:
		r.State, r.Word, r.Value = "down", "No answer", ""
		r.Tip = "Your DNS server doesn't answer, but Cloudflare's does. Restart your router, or choose another server on the DNS page."
	case c.DNS >= slowDNS && c.OtherDNS > 0 && c.DNS >= c.OtherDNS+dnsWorse:
		r.State, r.Word = "degraded", "Slow"
		r.Tip = "Cloudflare's DNS (1.1.1.1) took " + shortTime(c.OtherDNS) + ". You can switch to it on the DNS page to open websites a little faster. Your ping in games stays the same."
	}
	return r
}

var gradeState = map[string]string{"A": "up", "B": "up", "C": "degraded", "D": "down", "F": "down"}

func busyRow(c connection.Checkup) checkRow {
	r := checkRow{ID: "busy", Name: "Ping during downloads and uploads", State: "waiting", Word: "Not tested"}
	switch {
	case errors.Is(c.BusyErr, connection.ErrNotAsked):
		return checkRow{}
	case errors.Is(c.BusyErr, connection.ErrNoneAnswered):
		return r
	case errors.Is(c.BusyErr, connection.ErrShaky):
		r.Tip = "Too many pings were lost even without downloads. Fix that first, then try again."
		return r
	case errors.Is(c.BusyErr, connection.ErrTooFast):
		r.Tip = "Your connection is so fast that the test reached its data limit before it had a result."
		return r
	case c.BusyErr != nil:
		r.Tip = "The test couldn't use your full speed. Cloudflare's speed test may be busy, so try again later."
		return r
	}
	b := c.Busy
	grade := b.Grade()
	r.State, r.Word = gradeState[grade], "Grade "+grade
	r.Value = fmt.Sprintf("%s normally, %s while downloading (%s), %s while uploading (%s)",
		shortTime(b.Idle), shortTime(b.Down.Ping), speedText(b.Down.Speed), shortTime(b.Up.Ping), speedText(b.Up.Speed))
	if r.State != "up" {
		r.Tip = "Downloads at home can make your games lag. If your router has QoS, SQM or Smart Queue, turn it on and set it to about 90% of your speed. Until then, pause downloads and cloud backups while you play."
	}
	return r
}

// speedText is a speed like people know it from their contract.
func speedText(bits float64) string {
	switch mbps := bits / 1e6; {
	case mbps >= 999.5:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", mbps/1000), ".0") + " Gbps"
	case mbps < 9.95:
		return fmt.Sprintf("%.1f Mbps", mbps)
	default:
		return fmt.Sprintf("%.0f Mbps", mbps)
	}
}

// checkup answers with a line of JSON for every step that starts, and one
// with the result at the end.
func (a *admin) checkup(w http.ResponseWriter, r *http.Request) {
	if !a.connection.Status().On {
		http.NotFound(w, r)
		return
	}
	// About 28 seconds, more if things don't answer. Longer than the server
	// normally waits (WriteTimeout in cmd/crayonkat).
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Now().Add(75 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		slog.Warn("more time for the checkup", "err", err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 70*time.Second)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	started := false
	say := func(line map[string]string) {
		if !started {
			started = true
			w.Header().Set("Content-Type", "application/x-ndjson")
		}
		_ = json.NewEncoder(w).Encode(line)
		_ = rc.Flush()
	}
	c, err := a.connection.Checkup(ctx, r.PostFormValue("busy") == "1", func(s connection.Step) { say(map[string]string{"step": string(s)}) })
	switch {
	case r.Context().Err() != nil:
		return // The window was closed.
	case errors.Is(err, connection.ErrBusy):
		http.Error(w, "Another test is running. Try again in a few seconds.", http.StatusConflict)
		return
	case err != nil:
		slog.Error("checkup", "err", err)
		say(map[string]string{"error": "The checkup couldn't finish. Details are in CrayonKat's log."})
		return
	}
	if c.BusyErr != nil && !errors.Is(c.BusyErr, connection.ErrNotAsked) {
		slog.Warn("busy line test", "err", c.BusyErr)
	}
	res := checkupView(c)
	a.lastCheckup.compare(res.Rows)
	var html strings.Builder
	if err := templates.ExecuteTemplate(&html, "connection-checkup", res); err != nil {
		slog.Error("render the checkup", "err", err)
		say(map[string]string{"error": "The checkup couldn't finish. Details are in CrayonKat's log."})
		return
	}
	say(map[string]string{"html": html.String()})
}

// showProvider turns the provider's name on or off.
func (a *admin) showProvider(w http.ResponseWriter, r *http.Request) {
	if a.provider == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.provider.SetOn(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save provider setting", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/connection", http.StatusSeeOther)
}
