package status

import (
	"bytes"
	_ "embed"
	"html/template"
	"log/slog"
	"net/http"
	"time"
)

//go:embed page.html
var pageHTML string

// pageTmpl is parsed once at startup. html/template escapes every value, so a
// monitor name can't inject HTML into the page.
var pageTmpl = template.Must(template.New("page").Parse(pageHTML))

// Handler serves the status page. It answers GET / only: anything else is a
// 404 (or 405 for other methods), so the page doesn't show up on random paths.
// showLinks turns on "Visit site" links for http(s) monitors; it's off by
// default because anyone who can see the page would see those addresses.
func Handler(store *Store, showLinks bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		// Render into a buffer first. If the template fails halfway, the
		// visitor gets a clean 500 instead of half a page marked 200 OK.
		var buf bytes.Buffer
		if err := pageTmpl.Execute(&buf, buildPage(store.Snapshot(), time.Now(), showLinks)); err != nil {
			slog.Error("render status page", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// A failed write only means the visitor went away; nothing to do.
		_, _ = buf.WriteTo(w)
	})
	return mux
}
