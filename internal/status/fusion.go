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
		notes = append(notes, "Press Test my speed once with these connections. Net Fusion needs to know how fast each one is to share your traffic well.")
	}
	if fusion.SameLine(s.Links) {
		notes = append(notes, "Two of these use the same router, so together they aren't faster. A phone with mobile data is a separate connection.")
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
	const cuts = "Turning it on or off briefly interrupts downloads."
	switch {
	case !s.Supported:
		return "Net Fusion only works on Windows for now", ""
	case s.State == fusion.Asking:
		return "Windows needs your permission", "Click Yes in the window that opened. Net Fusion needs it to change where your traffic goes."
	case s.State == fusion.Starting:
		return "Combining your connections", "This takes a few seconds."
	case s.State == fusion.Paused:
		return "Paused while you play " + s.Game, "Your game uses your normal connection. Net Fusion turns on again 30 seconds after you close the game."
	case s.State == fusion.On && working < 2:
		return "Net Fusion is on, with one connection", "There's nothing to combine yet. A second connection joins automatically when you plug it in."
	case s.State == fusion.On:
		return fmt.Sprintf("%d connections, combined", working), "New downloads use all of them. Net Fusion pauses while you play a game it knows."
	case working < 2:
		return "Add a second connection", "Connect your phone with a cable and turn on USB tethering, or join its hotspot. Net Fusion then uses both connections at once to increase your download speed."
	}
	return "Use all your connections at once", fmt.Sprintf("Net Fusion combines your %d connections to increase your download speed. %s", working, cuts)
}

func toFusionTest(t fusion.Test, links int, now time.Time) fusionTest {
	v := fusionTest{Running: t.Running, Now: t.Now, Err: t.Err, Alone: t.Alone, Most: megabytes(fusion.TestMost(max(links, 1)))}
	if t.Running {
		v.Step = "All connections together"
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
		how = "measured as if Net Fusion were on"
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

// errTunnelFirst is for Net Fusion while all traffic goes through Cloudflare.
var errTunnelFirst = errors.New("on the DNS page, set Protection to Off first. Net Fusion can't run at the same time")

// switchFusion and testFusion answer with the words of a refusal, for the page.
func (a *admin) switchFusion(w http.ResponseWriter, r *http.Request) {
	a.fusionDid(w, r, a.setFusion(r.PostFormValue("on") == "1"))
}

func (a *admin) setFusion(on bool) error {
	if on && a.tunnelOn() {
		return errTunnelFirst
	}
	return a.fusion.SetOn(on)
}

func (a *admin) testFusion(w http.ResponseWriter, r *http.Request) {
	a.fusionDid(w, r, a.fusion.StartTest())
}

func (a *admin) fusionDid(w http.ResponseWriter, r *http.Request, err error) {
	var playing *fusion.GameError
	switch {
	case err == nil:
		http.Redirect(w, r, "/admin/fusion", http.StatusSeeOther)
	case errors.As(err, &playing), errors.Is(err, fusion.ErrVPN), errors.Is(err, fusion.ErrOneLink), errors.Is(err, fusion.ErrBusy), errors.Is(err, fusion.ErrTestBreak), errors.Is(err, errTunnelFirst):
		http.Error(w, fusionSays(err), http.StatusConflict)
	default:
		slog.Error("Net Fusion", "err", err)
		http.Error(w, "Something went wrong. Details are in crayonkat.log.", http.StatusInternalServerError)
	}
}
