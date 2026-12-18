package status

import (
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// This file is the dashboard: add, edit and delete monitors in the browser.
// Plain HTML forms, no JavaScript. After every successful POST the browser
// is sent back to the list, so a refresh never submits the same change twice.

type admin struct {
	store    *Store
	monitors *Monitors
}

func adminHandler(store *Store, monitors *Monitors) http.Handler {
	a := &admin{store: store, monitors: monitors}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin", a.list)
	mux.HandleFunc("GET /admin/new", a.newForm)
	mux.HandleFunc("POST /admin/monitors", a.create)
	mux.HandleFunc("GET /admin/monitors/{name}/edit", a.editForm)
	mux.HandleFunc("POST /admin/monitors/{name}", a.update)
	mux.HandleFunc("POST /admin/monitors/{name}/delete", a.remove)
	// Even on localhost, any website open in the browser could post a form
	// to 127.0.0.1 (cross-site request forgery). CrossOriginProtection
	// refuses POSTs that come from another site.
	return localOnly(http.NewCrossOriginProtection().Handler(mux))
}

// localOnly refuses requests that don't come from someone at this machine.
// There's no login yet, so this is the dashboard's only lock.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fromThisMachine(r) {
			http.Error(w, "the dashboard only opens on the machine CrayonKat runs on", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// proxyHeaders are added by proxies and tunnels to what they forward.
var proxyHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip"}

// fromThisMachine reports whether r comes straight from a browser on this
// machine. All three must hold:
//   - the Host names this machine. A malicious domain can point its name at
//     127.0.0.1 (DNS rebinding) and then count as "same site", but the
//     browser still sends that domain as Host.
//   - the connection comes from loopback.
//   - no proxy marked it. A proxy or tunnel running on this machine also
//     connects from 127.0.0.1 and can forward with Host 127.0.0.1, which
//     would hand the dashboard to whoever reaches the proxy.
//
// A proxy that adds none of these headers still gets through, so the README
// says not to put the dashboard behind one.
func fromThisMachine(r *http.Request) bool {
	for _, h := range proxyHeaders {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	return isLoopback(r.Host) && isLoopback(r.RemoteAddr)
}

// isLoopback reports whether a host or host:port names this machine.
func isLoopback(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// adminRow is one monitor in the dashboard list.
type adminRow struct {
	Name, Kind, Target, Every string
	State, Word               string
}

type adminPage struct {
	Nav  nav
	Rows []adminRow
	Cat  template.HTML // shown when there are no monitors yet
}

func (a *admin) list(w http.ResponseWriter, r *http.Request) {
	latest := make(map[string]Check)
	for _, m := range a.store.Snapshot() {
		if len(m.Checks) > 0 {
			latest[m.Name] = m.Checks[len(m.Checks)-1]
		}
	}
	p := adminPage{Nav: nav{Active: "admin", Admin: true}, Cat: cats["invite"]}
	for _, m := range a.monitors.List() {
		row := adminRow{Name: m.Name, Kind: kindOf(m.Target), Target: m.Target, Every: every(m.Interval), State: "waiting", Word: "Waiting"}
		if c, ok := latest[m.Name]; ok {
			row.State, row.Word = stateOf[c.Status], wordOf(c.Status, c.Reason)
		}
		p.Rows = append(p.Rows, row)
	}
	render(w, "admin", p, http.StatusOK)
}

func (a *admin) newForm(w http.ResponseWriter, r *http.Request) {
	f := monitorForm{Kind: "website", Interval: scheduler.FormatInterval(defaultFormInterval)}
	a.renderForm(w, f, http.StatusOK)
}

func (a *admin) editForm(w http.ResponseWriter, r *http.Request) {
	m, ok := a.monitors.Get(r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	f := monitorForm{Editing: m.Name, Name: m.Name, Interval: scheduler.FormatInterval(m.Interval)}
	f.Kind, f.Address = splitTarget(m.Target)
	a.renderForm(w, f, http.StatusOK)
}

func (a *admin) create(w http.ResponseWriter, r *http.Request) {
	f := formFrom(r)
	a.save(w, r, f, a.monitors.Add)
}

func (a *admin) update(w http.ResponseWriter, r *http.Request) {
	f := formFrom(r)
	f.Editing = r.PathValue("name")
	a.save(w, r, f, func(m scheduler.Monitor) error { return a.monitors.Edit(f.Editing, m) })
}

func (a *admin) remove(w http.ResponseWriter, r *http.Request) {
	err := a.monitors.Delete(r.PathValue("name"))
	switch {
	case errors.Is(err, ErrNoMonitor):
		http.NotFound(w, r)
	case err != nil:
		slog.Error("delete monitor", "err", err)
		http.Error(w, "couldn't save the change: "+err.Error(), http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	}
}

// save applies a submitted form. On a problem the form comes back with the
// error next to its field and everything typed still in it.
func (a *admin) save(w http.ResponseWriter, r *http.Request, f monitorForm, apply func(scheduler.Monitor) error) {
	m, err := f.monitor()
	if err == nil {
		err = apply(m)
	}
	if errors.Is(err, ErrNoMonitor) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		code := f.setError(err)
		a.renderForm(w, f, code)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (a *admin) renderForm(w http.ResponseWriter, f monitorForm, code int) {
	f.Nav = nav{Active: "admin", Admin: true}
	f.Kinds = kindOptions(f.Kind)
	f.Intervals = suggestionOptions()
	render(w, "form", f, code)
}

// monitorForm is the add and edit form, as typed.
type monitorForm struct {
	Nav     nav
	Editing string // the name being edited, empty when adding

	Name, Kind, Address, Interval string
	Kinds                         []option
	Intervals                     []option // suggestions for the typed interval

	// Errors, shown next to their field. Err is for the form as a whole.
	NameErr, AddressErr, IntervalErr, Err string
}

type option struct {
	Value, Label string
	Selected     bool
}

func formFrom(r *http.Request) monitorForm {
	return monitorForm{
		Name:     r.FormValue("name"),
		Kind:     r.FormValue("kind"),
		Address:  r.FormValue("address"),
		Interval: r.FormValue("interval"),
	}
}

// monitor turns the form into a monitor. Only the interval is checked here;
// the rest is up to scheduler.Validate, so the file and the form follow the
// same rules.
func (f monitorForm) monitor() (scheduler.Monitor, error) {
	d, err := parseFormInterval(f.Interval)
	if err != nil {
		return scheduler.Monitor{}, &scheduler.InvalidError{Field: "interval", Err: err}
	}
	return scheduler.Monitor{Name: strings.TrimSpace(f.Name), Target: targetFrom(f.Kind, f.Address), Interval: d}, nil
}

// setError puts err next to the field it's about, and returns the status
// code to answer with: 422 for bad input, 500 when saving failed.
func (f *monitorForm) setError(err error) int {
	var ie *scheduler.InvalidError
	if !errors.As(err, &ie) {
		slog.Error("save monitor", "err", err)
		f.Err = "Couldn't save the change: " + err.Error()
		return http.StatusInternalServerError
	}
	msg := ie.Err.Error()
	switch ie.Field {
	case "name":
		f.NameErr = msg
	case "target":
		f.AddressErr = msg
	case "interval":
		f.IntervalErr = msg
	default:
		f.Err = msg
	}
	return http.StatusUnprocessableEntity
}

// kinds are the check types the form offers, in order. The type picks the
// scheme, so nobody has to type tcp:// themselves.
var kinds = []struct{ value, label string }{
	{"website", "Website"},
	{"port", "Port"},
	{"dns", "DNS"},
	{"cert", "Certificate"},
}

func kindOptions(selected string) []option {
	out := make([]option, len(kinds))
	for i, k := range kinds {
		out[i] = option{k.value, k.label, k.value == selected}
	}
	return out
}

// intervalSuggestions fill the interval box's list. Any other interval can
// be typed; the 10s minimum is checked by scheduler.Validate.
var intervalSuggestions = []time.Duration{
	10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute,
	time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

const defaultFormInterval = time.Minute

func suggestionOptions() []option {
	out := make([]option, len(intervalSuggestions))
	for i, d := range intervalSuggestions {
		out[i] = option{Value: scheduler.FormatInterval(d), Label: every(d)}
	}
	return out
}

// unitWords turns the ways people write units into Go's. Longer words come
// first: at each position the replacer tries them in this order.
var unitWords = strings.NewReplacer(
	"seconds", "s", "second", "s", "secs", "s", "sec", "s",
	"minutes", "m", "minute", "m", "mins", "m", "min", "m",
	"hours", "h", "hour", "h", "hrs", "h", "hr", "h",
)

// parseFormInterval reads a typed interval: Go's "1h30m", or the way people
// write it, like "5 min" or "2 hours". A bare number is refused rather than
// guessed as seconds or minutes.
func parseFormInterval(s string) (time.Duration, error) {
	s = strings.ToLower(strings.ReplaceAll(s, " ", ""))
	d, err := time.ParseDuration(unitWords.Replace(s))
	if err != nil {
		return 0, errors.New("type a time like 30s, 5 min or 2h")
	}
	return d, nil
}

// targetFrom builds a target from the form's type and address, so nobody
// has to type tcp:// themselves.
func targetFrom(kind, address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return ""
	}
	switch kind {
	case "website":
		// http:// or https:// matters here, so a typed one is kept.
		if strings.Contains(address, "://") {
			return address
		}
		return "https://" + address
	case "port":
		return "tcp://" + stripScheme(address)
	case "dns":
		return "dns://" + stripScheme(address)
	case "cert":
		// A pasted https://site/path is fine: only the host matters, and
		// it's on 443 unless a port was given.
		host, _, _ := strings.Cut(stripScheme(address), "/")
		if _, _, err := net.SplitHostPort(host); err != nil {
			host += ":443"
		}
		return "tls://" + host
	}
	// Not one of the form's types: leave it for validation to judge.
	return address
}

// stripScheme drops a scheme typed out of habit, like https:// on a port.
func stripScheme(address string) string {
	if _, rest, ok := strings.Cut(address, "://"); ok {
		return rest
	}
	return address
}

// splitTarget is the reverse of targetFrom, for the edit form.
func splitTarget(target string) (kind, address string) {
	scheme, rest, _ := strings.Cut(target, "://")
	switch scheme {
	case "tcp":
		return "port", rest
	case "dns":
		return "dns", rest
	case "tls":
		return "cert", rest
	}
	return "website", target
}
