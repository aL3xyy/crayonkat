package status

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/update"
)

// This file is the gear menu in the top bar of dashboard pages: looking for
// updates on or off, Check now, and the popup when a newer version is out.

// settingsMenu is what the gear menu shows.
type settingsMenu struct {
	// Back is the page the menu is on. A change comes back to it, so using
	// the menu never moves anyone to another page.
	Back string
	// Updates is false for a build between tags, which never looks.
	Updates bool
	On      bool
	Newer   *update.Release
	Said    string // what the last look found, in words
	// Internet is false when there are no hosts to test, which leaves
	// nothing to switch.
	Internet, InternetOn bool
}

func (a *admin) settings(r *http.Request) *settingsMenu {
	m := &settingsMenu{Back: "/admin"}
	// A page shown after a POST, like a form with a mistake in it, has no
	// address of its own to come back to.
	if r.Method == http.MethodGet {
		m.Back = r.URL.EscapedPath()
	}
	if a.internet != nil {
		m.Internet, m.InternetOn = true, a.internet.Status().On
	}
	if a.updates == nil {
		return m
	}
	s := a.updates.Status()
	m.Updates, m.On = true, s.On
	if s.Found.Version != "" {
		m.Newer = &s.Found
	}
	m.Said = saidAbout(s, time.Now())
	return m
}

// saidAbout puts the last look into words. The error itself is only in the
// log: "dial tcp: lookup github.com: no such host" helps nobody in a menu.
func saidAbout(s update.Status, now time.Time) string {
	switch {
	case s.Checked.IsZero() && !s.On:
		return "Off · Check now still works"
	case s.Checked.IsZero():
		return "Not checked yet"
	case errors.Is(s.Err, update.ErrSignature):
		// Someone may be serving a fake list. Worth more than "couldn't".
		return "The update list failed its signature check · " + ago(now, s.Checked)
	case s.Err != nil:
		return "Couldn't check · " + ago(now, s.Checked)
	case s.Found.Version != "":
		return "Checked " + ago(now, s.Checked)
	default:
		return "Up to date · checked " + ago(now, s.Checked)
	}
}

// switchUpdates turns the look every 6 hours on or off.
func (a *admin) switchUpdates(w http.ResponseWriter, r *http.Request) {
	if a.updates == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.updates.SetOn(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save update setting", "err", err)
		http.Error(w, "couldn't save the change: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}

// switchInternet turns the internet check on or off.
func (a *admin) switchInternet(w http.ResponseWriter, r *http.Request) {
	if a.internet == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.internet.SetOn(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save internet check setting", "err", err)
		http.Error(w, "couldn't save the change: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}

// checkUpdates looks for a new version right away. A failed look still goes
// back to the page: the menu says it couldn't check.
func (a *admin) checkUpdates(w http.ResponseWriter, r *http.Request) {
	if a.updates == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.updates.CheckNow(r.Context()); err != nil && r.Context().Err() == nil {
		slog.Warn("look for a new version", "err", err)
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}

// backTo is the dashboard page a change came from. Anything else goes to the
// list: the address comes from the form, and taking it as it is would let a
// link send people to another site after the change (an open redirect).
func backTo(r *http.Request) string {
	if back := r.PostFormValue("back"); back == "/admin" || strings.HasPrefix(back, "/admin/") {
		return back
	}
	return "/admin"
}
