package status

import (
	"embed"
	"html/template"
	"net/http"
	"strings"
)

// The flags are from circle-flags (MIT, see flags/LICENSE). Pictures, because
// Windows has no flags in its fonts and shows "SG" instead.
//
//go:embed flags/*.svg flags/LICENSE
var flagFiles embed.FS

// flagOf is the name of the flag for the code of a country, empty if there's
// none.
func flagOf(code string) string {
	if len(code) != 2 {
		return ""
	}
	code = strings.ToLower(code)
	if _, err := flagFiles.ReadFile("flags/" + code + ".svg"); err != nil {
		return ""
	}
	return code
}

// flag is the picture. The name of the city is always next to it, so a screen
// reader can skip it.
func flag(name string) template.HTML {
	if name == "" {
		return ""
	}
	return template.HTML(`<img class="flag" src="/admin/flags/` + template.HTMLEscapeString(name) + `.svg" alt="" width="16" height="16">`)
}

func serveFlag(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutSuffix(r.PathValue("file"), ".svg")
	if !ok || flagOf(name) == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFileFS(w, r, flagFiles, "flags/"+flagOf(name)+".svg")
}
