package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/update"
)

// This file is the settings window: the internet check and looking for
// updates on or off, Check now, and the popup when a newer version is out.

// settingsMenu is what the settings window shows.
type settingsMenu struct {
	// Back is the page the menu is on. A change comes back to it, so using
	// the menu never moves anyone to another page.
	Back string
	// Version is the one that's running.
	Version string
	// Releases are the release notes from v1 on, the newest first.
	Releases []releaseNotes
	// Windows is true where Windows asks before something gets admin rights.
	Windows bool
	// Updates is false for a build between tags, which never looks.
	Updates bool
	On      bool
	Newer   *update.Release
	Said    string // what the last look found, in words
	// Install says if the newer one can be installed from here.
	Install bool
	// Installing is true from the click to the restart. InstallSaid is how
	// far it is, or why it failed.
	Installing  bool
	InstallSaid string
	// Internet is false when there are no hosts to test, which leaves
	// nothing to switch.
	Internet, InternetOn bool
	// Cat is true while the cat is shown.
	Cat bool
	// Checkup is false where nothing can be pinged.
	Checkup bool
	// Questions are the common ones, with their answers.
	Questions []questionGroup
	// Background is false without a window of its own, like on a server.
	Background, BackgroundOn bool
	// Licenses is true if there's a page with those of others.
	Licenses bool
}

// releaseNotes is a version in the settings.
type releaseNotes struct {
	update.Version
	Yours, Open bool
}

// notesFor marks the version that runs and opens it. A build between two
// versions isn't in the list, so it opens the newest. The list starts with
// v1.0.0, so until then the settings don't have this section.
func notesFor(changelog, running string) []releaseNotes {
	var list []releaseNotes
	open := 0
	for _, v := range update.Versions(changelog) {
		if strings.HasPrefix(v.Version, "v0.") {
			continue
		}
		yours := v.Version == running
		if yours {
			open = len(list)
		}
		list = append(list, releaseNotes{Version: v, Yours: yours})
	}
	if len(list) > 0 {
		list[open].Open = true
	}
	return list
}

func (a *admin) settings(r *http.Request) *settingsMenu {
	m := &settingsMenu{Back: "/admin", Version: a.version, Releases: a.releases, Windows: runtime.GOOS == "windows", Cat: a.menu.HasCat(), Licenses: a.licenses}
	// A page shown after a POST, like a form with a mistake in it, has no
	// address of its own to come back to.
	if r.Method == http.MethodGet {
		m.Back = r.URL.EscapedPath()
	}
	if a.internet != nil {
		m.Internet, m.InternetOn = true, a.internet.Status().On
	}
	if a.background != nil {
		m.Background, m.BackgroundOn = true, a.background.On()
	}
	m.Questions = questions(m.Windows, m.Background)
	m.Checkup = a.connection != nil && a.connection.CanPing()
	if a.updates == nil {
		return m
	}
	s := a.updates.Status()
	m.Updates, m.On = true, s.On
	if s.Found.Version != "" {
		m.Newer = &s.Found
	}
	m.Said = saidAbout(s, time.Now())
	if a.install != nil && s.Found.File.Name != "" {
		p := a.install.Progress()
		m.Install = true
		m.Installing = p.State == update.Downloading || p.State == update.Restarting
		// A failure only matters while that version is still the newest.
		if m.Installing || p.Version == s.Found.Version {
			m.InstallSaid = saidInstalling(p)
		}
	}
	return m
}

// saidInstalling puts an install into words. Like above, the error itself is
// only in the log.
func saidInstalling(p update.Progress) string {
	version := update.Label(p.Version)
	switch {
	case p.State == update.Downloading:
		return fmt.Sprintf("Downloading %s… %d%%", version, p.Percent)
	case p.State == update.Restarting:
		return "Installing " + version + ". CrayonKat closes and reopens."
	case p.State != update.Failed:
		return ""
	case errors.Is(p.Err, update.ErrWentBack):
		return version + " didn't start, so CrayonKat went back to your previous version. No data was lost."
	case errors.Is(p.Err, update.ErrWrongFile):
		return "The download of " + version + " didn't match the released file, so it was deleted. Try again later."
	case errors.Is(p.Err, fs.ErrPermission):
		return "CrayonKat doesn't have permission to change its own folder. Download " + version + " instead."
	default:
		return version + " couldn't be installed. Details are in crayonkat.log."
	}
}

// startInstall starts to install the new version. The page then asks
// installProgress how far it is: a download takes longer than one request may.
func (a *admin) startInstall(w http.ResponseWriter, r *http.Request) {
	if a.install == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.install.Start(); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}

func (a *admin) installProgress(w http.ResponseWriter, r *http.Request) {
	if a.install == nil {
		http.NotFound(w, r)
		return
	}
	p := a.install.Progress()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		State update.InstallState `json:"state"`
		Said  string              `json:"said"`
	}{p.State, saidInstalling(p)})
}

// saidAbout puts the last look into words. The error itself is only in the
// log: "dial tcp: lookup github.com: no such host" helps nobody in a menu.
func saidAbout(s update.Status, now time.Time) string {
	switch {
	case s.Checked.IsZero() && !s.On:
		return "Off · You can still check now"
	case s.Checked.IsZero():
		return "Not checked yet"
	case errors.Is(s.Err, update.ErrSignature):
		// Someone may be serving a fake list. Worth more than "couldn't".
		return "The update couldn't be verified · " + ago(now, s.Checked)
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
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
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
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}

// switchBackground says if CrayonKat keeps running when its window is closed.
func (a *admin) switchBackground(w http.ResponseWriter, r *http.Request) {
	if a.background == nil {
		http.NotFound(w, r)
		return
	}
	if err := a.background.SetOn(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save background setting", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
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

// backTo is the page a change came from. Anything else goes to the
// list: the address comes from the form, and taking it as it is would let a
// link send people to another site after the change (an open redirect).
func backTo(r *http.Request) string {
	if back := r.PostFormValue("back"); back == "/" || back == "/admin" || strings.HasPrefix(back, "/admin/") || strings.HasPrefix(back, "/m/") {
		return back
	}
	return "/admin"
}
