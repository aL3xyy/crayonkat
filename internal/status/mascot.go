package status

import (
	"html/template"
	"log/slog"
	"net/http"
)

// HasCat is true while the cat is shown on the pages.
func (m *Menu) HasCat() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.saved.NoCat
}

// ShowCat brings the cat back or hides it on every page, and saves that.
func (m *Menu) ShowCat(on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.saved
	next.NoCat = !on
	return m.save(next)
}

// cat is the drawing with this name, or nothing while the cat is hidden. Every
// page gets its cat here.
func (m *Menu) cat(name string) template.HTML {
	if !m.HasCat() {
		return ""
	}
	return cats[name]
}

func (a *admin) switchCat(w http.ResponseWriter, r *http.Request) {
	if err := a.menu.ShowCat(r.PostFormValue("on") == "1"); err != nil {
		slog.Error("save cat setting", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, backTo(r), http.StatusSeeOther)
}
