package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/fusion"
)

// Fusion is what the dashboard needs from fusion.Fusion.
type Fusion interface {
	Status() fusion.Status
	SetOn(on bool) error
	StartTest() error
}

// fusionPage is what fusion.html shows. The script gets the same as JSON, once a
// second.
type fusionPage struct {
	Nav nav           `json:"-"`
	Cat template.HTML `json:"-"`

	Supported bool          `json:"supported"`
	State     fusion.State  `json:"state"`
	Head      string        `json:"head"`
	Sub       string        `json:"sub"`
	Err       string        `json:"err"`
	Note      string        `json:"note"` // Something to know about these connections.
	Links     []fusion.Link `json:"links"`
	Test      fusionTest    `json:"test"`
}

// fusionTest is the speed before and with Net Fusion.
type fusionTest struct {
	Running bool              `json:"running"`
	Step    string            `json:"step"` // What's being measured, in words.
	Up      bool              `json:"up"`
	Now     float64           `json:"now"`
	Err     string            `json:"err"`
	Again   string            `json:"again"` // The time the next test can start, empty if now.
	Done    bool              `json:"done"`
	Alone   []fusion.Measured `json:"alone"`
	Before  float64           `json:"before"`
	Name    string            `json:"name"` // The connection that was the fastest.
	After   float64           `json:"after"`
	Times   string            `json:"times"`  // Like "1.8", empty if it's about the same.
	Upload  string            `json:"upload"` // Before and after, in words.
	About   string            `json:"about"`
	Most    string            `json:"most"` // How much data the next one may use.
}

func (a *admin) fusionView(now time.Time) fusionPage {
	s := a.fusion.Status()
	p := fusionPage{Supported: s.Supported, State: s.State, Links: s.Links, Err: fusionSays(s.Err), Test: toFusionTest(s.Test, len(s.Links), now)}
	if p.Links == nil {
		p.Links = []fusion.Link{}
	}
	p.Head, p.Sub = fusionText(s)
	p.Note = fusionNote(s)
	return p
}

// fusionNote is something to know about these connections, or nothing.
func fusionNote(s fusion.Status) string {
	if !s.Supported {
		return ""
	}
	var working []fusion.Link
	measured := 0
	for _, l := range s.Links {
		if !l.Works {
			continue
		}
		working = append(working, l)
		if slices.ContainsFunc(s.Test.Alone, func(m fusion.Measured) bool { return m.Name == l.Name && m.Kind == l.Kind && m.Up > 0 }) {
			measured++
		}
	}
	var notes []string
	// With only one line there's nothing a test could share better.
	if n := len(working); n > 1 && measured < n && !(n == 2 && fusion.SameLine(working)) {
		notes = append(notes, "Press Test my speed once with these connections. Until then Net Fusion doesn't know how fast each one is, and can't share your traffic well.")
	}
	if fusion.SameLine(s.Links) {
		notes = append(notes, "Two of these go to the same router, so they share one line and won't add up. A phone with mobile data does.")
	}
	return strings.Join(notes, " ")
}

// fusionText is the headline and what's under it.
func fusionText(s fusion.Status) (head, sub string) {
	working := 0
	for _, l := range s.Links {
		if l.Works {
			working++
		}
	}
	const cuts = "Turning it on or off cuts open downloads for a moment."
	switch {
	case !s.Supported:
		return "Net Fusion only works on Windows so far", "The rest of CrayonKat works here."
	case s.State == fusion.Asking:
		return "Windows wants your OK", "Click Yes in the window that opened. Net Fusion needs it to change where your traffic goes."
	case s.State == fusion.Starting:
		return "Mixing your connections", "This takes a few seconds."
	case s.State == fusion.Paused:
		return "Paused while you play " + s.Game, "Your game uses your normal connection. Net Fusion comes back 30 seconds after you close it."
	case s.State == fusion.On && working < 2:
		return "Net Fusion is on, with one connection", "There's nothing to add up yet. A second one joins by itself when you plug it in."
	case s.State == fusion.On:
		return fmt.Sprintf("%d connections, one speed", working), "New downloads spread over all of them. It pauses by itself while you play."
	case working < 2:
		return "Add a second connection", "Plug in your phone and turn on USB tethering, or join its hotspot. Then Net Fusion adds its speed to yours."
	}
	return "Use all your internet at once", fmt.Sprintf("Net Fusion mixes your %d connections into one. %s", working, cuts)
}

func toFusionTest(t fusion.Test, links int, now time.Time) fusionTest {
	v := fusionTest{Running: t.Running, Now: t.Now, Err: t.Err, Alone: t.Alone, Most: megabytes(fusion.TestMost(max(links, 1)))}
	if t.Running {
		v.Step = "All together"
		if t.Step != "" {
			v.Step = "Only " + t.Step
		}
		v.Up = t.Up
		if t.Up {
			v.Step += ", upload"
		}
	}
	if now.Before(t.Again) {
		// Rounded up, or it would still be too early at that time.
		v.Again = t.Again.Add(time.Minute - 1).Format("15:04")
		v.Err += " You can test again at " + v.Again + "."
	}
	best := t.Best()
	if t.At.IsZero() || best.Mbps <= 0 {
		return v
	}
	v.Done, v.Before, v.Name, v.After = true, best.Mbps, best.Name, t.Together
	// Two tests of the same line differ by some percent too.
	if times := t.Together / best.Mbps; len(t.Alone) > 1 && times >= 1.1 {
		v.Times = fmt.Sprintf("%.1f", times)
	}
	if up := t.BestUp(); up > 0 {
		v.Upload = fmt.Sprintf("Upload: %.0f Mbit/s before, %.0f with Net Fusion.", up, t.TogetherUp)
	}
	how := "measured with Net Fusion on"
	if !t.Live {
		how = "measured the way Net Fusion would do it"
	}
	v.About = fmt.Sprintf("Download, %s, %s. Used %s.", how, ago(now, t.At), megabytes(t.Used))
	return v
}

func megabytes(n int64) string {
	if n >= 1_000_000_000 {
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%d MB", n/1_000_000)
}

// fusionSays makes an error something to read on the page.
func fusionSays(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	_, n := utf8.DecodeRuneInString(s)
	return strings.TrimSuffix(strings.ToUpper(s[:n])+s[n:], ".") + "."
}

func (a *admin) fusionPage(w http.ResponseWriter, r *http.Request) {
	p := a.fusionView(time.Now())
	p.Nav, p.Cat = a.nav(r, "fusion"), a.menu.cat(fusing)
	render(w, "fusion", p, http.StatusOK)
}

func (a *admin) fusionLive(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a.fusionView(time.Now()))
}

// switchFusion and testFusion answer with the words of a refusal, for the page.
func (a *admin) switchFusion(w http.ResponseWriter, r *http.Request) {
	on := r.PostFormValue("on") == "1"
	if on && a.tunnelOn() {
		http.Error(w, "Turn off the mode on the DNS page first. Only one of them can send your traffic.", http.StatusConflict)
		return
	}
	a.fusionDid(w, r, a.fusion.SetOn(on))
}

func (a *admin) testFusion(w http.ResponseWriter, r *http.Request) {
	a.fusionDid(w, r, a.fusion.StartTest())
}

func (a *admin) fusionDid(w http.ResponseWriter, r *http.Request, err error) {
	var playing *fusion.GameError
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/fusion", http.StatusSeeOther)
	case errors.As(err, &playing), errors.Is(err, fusion.ErrVPN), errors.Is(err, fusion.ErrOneLink), errors.Is(err, fusion.ErrBusy), errors.Is(err, fusion.ErrTestBreak):
		http.Error(w, fusionSays(err), http.StatusConflict)
	default:
		slog.Error("Net Fusion", "err", err)
		http.Error(w, "That didn't work. The reason is in crayonkat.log.", http.StatusInternalServerError)
	}
}
