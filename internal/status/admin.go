package status

import (
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/probe"
	"github.com/aL3xyy/crayonkat/internal/scheduler"
	"github.com/aL3xyy/crayonkat/internal/visitor"
	"github.com/aL3xyy/crayonkat/internal/words"
)

// This file is the dashboard: add, edit and delete monitors in the browser.
// Plain HTML forms; scripts only add dragging and shrink pictures. After every successful POST the browser
// is sent back to the list, so a refresh never submits the same change twice.

type admin struct {
	store      *Store
	monitors   *Monitors
	pictures   Pictures
	alerts     *alert.Control
	updates    Updates
	install    Install
	internet   Internet
	background Background
	dns        DNS
	tunnel     Tunnel
	menu       *Menu
	// connection is nil when there's no Connection page.
	connection Connection
	servers    Servers
	riot       Riot
	provider   Provider
	near       Near
	home       Home
	routers    Routers
	router     Router
	fusion     Fusion
	// history is nil without a database.
	history *history.DB
	saving  Saving
	outages lastRead[connection.Outage]
	played  lastRead[connection.Session]
	detours lastRead[connection.Session]

	lastCheckup lastCheckup

	version, folder string
	releases        []releaseNotes
	licenses        bool
}

func newAdmin(store *Store, opts Options) *admin {
	return &admin{store: store, monitors: opts.Monitors, pictures: opts.Pictures, alerts: opts.Alerts, updates: opts.Updates, install: opts.Install, internet: opts.Internet, background: opts.Background, dns: opts.DNS, tunnel: opts.Tunnel, connection: opts.Connection, servers: opts.Servers, menu: opts.Menu, history: opts.History, saving: opts.Saving, riot: opts.Riot, provider: opts.Provider, near: opts.Near, home: opts.Home, routers: opts.Routers, router: opts.Router, fusion: opts.Fusion, version: opts.Version, folder: opts.Folder, releases: notesFor(opts.Changelog, opts.Version), licenses: opts.Notices != ""}
}

func (a *admin) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin", a.list)
	mux.HandleFunc("GET /admin/new", a.newForm)
	mux.HandleFunc("POST /admin/monitors", a.create)
	mux.HandleFunc("GET /admin/monitors/{name}/edit", a.editForm)
	mux.HandleFunc("POST /admin/monitors/{name}", a.update)
	mux.HandleFunc("POST /admin/monitors/{name}/move", a.move)
	mux.HandleFunc("POST /admin/monitors/{name}/delete", a.remove)
	mux.HandleFunc("GET /admin/alerts", a.alertsPage)
	mux.HandleFunc("POST /admin/alerts", a.saveAlerts)
	mux.HandleFunc("POST /admin/alerts/pause", a.pauseAlerts)
	mux.HandleFunc("POST /admin/alerts/remove", a.removeAlerts)
	mux.HandleFunc("POST /admin/alerts/test", a.testAlerts)
	mux.HandleFunc("POST /admin/alerts/chat", a.findChat)
	mux.HandleFunc("POST /admin/updates", a.switchUpdates)
	mux.HandleFunc("POST /admin/updates/check", a.checkUpdates)
	mux.HandleFunc("POST /admin/updates/install", a.startInstall)
	mux.HandleFunc("GET /admin/updates/install", a.installProgress)
	mux.HandleFunc("POST /admin/internet", a.switchInternet)
	mux.HandleFunc("POST /admin/background", a.switchBackground)
	mux.HandleFunc("POST /admin/menu", a.pinPage)
	mux.HandleFunc("POST /admin/menu/order", a.orderPages)
	mux.HandleFunc("POST /admin/mascot", a.switchCat)
	mux.HandleFunc("GET /admin/flags/{file}", serveFlag)
	mux.HandleFunc("GET /admin/dns", a.dnsPage)
	if a.dns != nil {
		mux.HandleFunc("GET /admin/dns/part", a.dnsPart)
		mux.HandleFunc("POST /admin/dns", a.pickDNS)
		// A POST, because it asks servers on the internet.
		mux.HandleFunc("POST /admin/dns/compare", a.compareDNS)
		mux.HandleFunc("POST /admin/dns/own", a.addDNS)
		mux.HandleFunc("POST /admin/dns/own/remove", a.removeDNS)
		mux.HandleFunc("POST /admin/dns/clear", a.clearDNS)
	}
	if a.connection != nil {
		mux.HandleFunc("GET /admin/connection", a.connectionPage)
		mux.HandleFunc("GET /admin/connection/live", a.connectionLive)
		mux.HandleFunc("GET /admin/connection/chart", a.connectionChart)
		mux.HandleFunc("GET /admin/connection/best", a.connectionBest)
		mux.HandleFunc("POST /admin/connection", a.switchConnection)
		mux.HandleFunc("POST /admin/connection/servers", a.changeServers)
		// A POST, because it sends pings. A GET could be started by any website.
		mux.HandleFunc("POST /admin/connection/pings", a.serverPings)
		mux.HandleFunc("POST /admin/connection/test", a.testGame)
		mux.HandleFunc("POST /admin/connection/checkup", a.checkup)
		mux.HandleFunc("POST /admin/connection/provider", a.showProvider)
		mux.HandleFunc("POST /admin/connection/games", a.followGames)
		mux.HandleFunc("POST /admin/connection/target", a.pingOther)
		mux.HandleFunc("POST /admin/connection/route", a.changeRoute)
		mux.HandleFunc("POST /admin/connection/way", a.checkWay)
		mux.HandleFunc("POST /admin/connection/layout", a.arrange)
		mux.HandleFunc("POST /admin/connection/place", a.setPlace)
		mux.HandleFunc("GET /admin/connection/land", serveLand)
	}
	if a.fusion != nil {
		mux.HandleFunc("GET /admin/fusion", a.fusionPage)
		mux.HandleFunc("GET /admin/fusion/live", a.fusionLive)
		mux.HandleFunc("POST /admin/fusion", a.switchFusion)
		mux.HandleFunc("POST /admin/fusion/test", a.testFusion)
	}
	// Even on localhost, any website open in the browser could post a form
	// to 127.0.0.1 (cross-site request forgery). CrossOriginProtection
	// refuses POSTs that come from another site.
	return localOnly(http.NewCrossOriginProtection().Handler(mux))
}

// localOnly refuses requests that don't come from someone at this machine.
// There's no login yet, so this is the dashboard's only lock.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !fromLoopback(r):
			http.Error(w, "The Dashboard only opens on the computer that runs CrayonKat.", http.StatusForbidden)
			return
		case visitor.IsOther(r.Context()):
			http.Error(w, "CrayonKat is already running in another Windows account on this PC, and its Dashboard only opens there.\n\nTo use CrayonKat in this account, quit it in the other one first.", http.StatusForbidden)
			return
		}
		noFrames(w)
		next.ServeHTTP(w, r)
	})
}

// noFrames keeps a page with buttons out of other websites. Any of them could
// show it in an invisible frame and get people to click there (clickjacking).
func noFrames(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY") // For older browsers.
}

// proxyHeaders are added by proxies and tunnels to what they forward.
var proxyHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip"}

// fromThisMachine reports whether r comes from the person who runs CrayonKat:
// straight from a browser on this machine, and on Windows not from someone
// else's account.
func fromThisMachine(r *http.Request) bool {
	return fromLoopback(r) && !visitor.IsOther(r.Context())
}

// fromLoopback reports whether r comes straight from a browser on this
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
func fromLoopback(r *http.Request) bool {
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
	Name, Picture, Kind, Target, Every string
	Logo                               template.HTML // Only for game servers.
	State, Word                        string
}

type adminPage struct {
	Nav  nav
	Rows []adminRow
	Cat  template.HTML // shown when there are no monitors yet

	Folder string
	// Offline is when this machine lost the internet, while it has, as a
	// time of day. Empty while online.
	Offline string
	// Unsaved is since when the history can't be saved, as a time of day. Empty
	// while it can.
	Unsaved string
	// HistoryDamaged is the history file, when it's damaged.
	HistoryDamaged string
	// AlertsDamaged means that alerts are off because their file was damaged.
	AlertsDamaged bool
}

func (a *admin) list(w http.ResponseWriter, r *http.Request) {
	latest := make(map[string]Check)
	now := time.Now()
	for _, m := range a.store.Snapshot() {
		if c, ok := m.current(now); ok {
			latest[m.Name] = c
		}
	}
	p := adminPage{Nav: a.nav(r, "admin"), Cat: a.menu.cat(drawing), Folder: a.folder}
	if a.internet != nil {
		if s := a.internet.Status(); s.Offline {
			p.Offline = words.Clock(s.Since, now, "15:04")
		}
	}
	if a.saving != nil {
		if since, err := a.saving.Trouble(); err != nil {
			p.Unsaved = words.Clock(since, now, "15:04")
			if history.Damaged(err) && a.history != nil {
				p.HistoryDamaged = a.history.Path()
			}
		}
	}
	p.AlertsDamaged = a.alerts != nil && a.alerts.Damaged()
	for _, m := range a.monitors.List() {
		row := adminRow{Name: m.Name, Picture: m.Picture, Kind: kindOf(m.Target), Target: readable(m.Target), Logo: logoFor(m.Target), Every: every(m.Interval), State: "waiting", Word: "Waiting"}
		if c, ok := latest[m.Name]; ok {
			row.State, row.Word = stateOf[c.Status], wordOf(c.Status, c.Reason)
		}
		p.Rows = append(p.Rows, row)
	}
	render(w, "admin", p, http.StatusOK)
}

func (a *admin) newForm(w http.ResponseWriter, r *http.Request) {
	f := monitorForm{Kind: "website", Interval: scheduler.FormatInterval(defaultFormInterval)}
	a.renderForm(w, r, f, http.StatusOK)
}

func (a *admin) editForm(w http.ResponseWriter, r *http.Request) {
	m, ok := a.monitors.Get(r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	f := monitorForm{Editing: m.Name, Name: m.Name, Picture: m.Picture, Interval: scheduler.FormatInterval(m.Interval)}
	f.Kind, f.Address = splitTarget(m.Target)
	if f.ExpectText = m.Expect.Text; m.Expect.Status != 0 {
		f.ExpectStatus = strconv.Itoa(m.Expect.Status)
	}
	a.renderForm(w, r, f, http.StatusOK)
}

func (a *admin) create(w http.ResponseWriter, r *http.Request) {
	f, ok := readForm(w, r)
	if !ok {
		return
	}
	a.save(w, r, f, a.monitors.Add)
}

func (a *admin) update(w http.ResponseWriter, r *http.Request) {
	f, ok := readForm(w, r)
	if !ok {
		return
	}
	f.Editing = r.PathValue("name")
	// Without this, saving another field would lose the picture.
	current, ok := a.monitors.Get(f.Editing)
	if !ok {
		http.NotFound(w, r)
		return
	}
	f.Picture = current.Picture
	a.save(w, r, f, func(m scheduler.Monitor) error { return a.monitors.Edit(f.Editing, m) })
}

// move puts a monitor after the one named in the form, or at the top when
// there's none.
func (a *admin) move(w http.ResponseWriter, r *http.Request) {
	finish(w, r, a.monitors.Move(r.PathValue("name"), r.FormValue("after")))
}

func (a *admin) remove(w http.ResponseWriter, r *http.Request) {
	m, _ := a.monitors.Get(r.PathValue("name"))
	err := a.monitors.Delete(r.PathValue("name"))
	a.dropPicture(m.Picture)
	finish(w, r, err)
}

// finish answers a change that has no form to show an error in.
func finish(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrNoMonitor):
		http.NotFound(w, r)
	case err != nil:
		slog.Error("save monitors", "err", err)
		http.Error(w, "Your change couldn't be saved: "+err.Error(), http.StatusInternalServerError)
	default:
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
	}
}

// dropPicture deletes a picture file if no monitor uses it anymore.
func (a *admin) dropPicture(name string) {
	used := func(m scheduler.Monitor) bool { return m.Picture == name }
	if name == "" || slices.ContainsFunc(a.monitors.List(), used) {
		return
	}
	// A file left behind only wastes a few KB, so it's not the user's problem.
	if err := a.pictures.remove(name); err != nil {
		slog.Warn("delete picture", "err", err)
	}
}

// save applies a submitted form. On a problem the form comes back with the
// error next to its field and everything typed still in it.
func (a *admin) save(w http.ResponseWriter, r *http.Request, f monitorForm, apply func(scheduler.Monitor) error) {
	m, err := f.monitor()
	if err == nil && f.Kind == "game" {
		if _, known := a.server(f.Address); !known {
			err = &scheduler.InvalidError{Field: "target", Err: errors.New("choose a server from the list")}
		}
	}
	if err == nil {
		m.Picture, err = f.savePicture(a.pictures)
	}
	if err == nil {
		err = apply(m)
		// If it worked the old picture isn't used anymore, else the new one.
		a.dropPicture(f.Picture)
		a.dropPicture(m.Picture)
	}
	if errors.Is(err, ErrNoMonitor) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		code := f.setError(err)
		a.renderForm(w, r, f, code)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// nav is the header and footer data every page shares for someone at this
// machine. open is the ID of the page it's for.
func (a *admin) nav(r *http.Request, open string) nav {
	return nav{Pages: a.menu.pages(open), Admin: true, Version: a.version, Settings: a.settings(r)}
}

func (a *admin) renderForm(w http.ResponseWriter, r *http.Request, f monitorForm, code int) {
	f.Nav = a.nav(r, "admin")
	f.Kinds = kindOptions(f.Kind)
	// Only where it can work, but a monitor that is one already can be edited.
	if a.servers != nil && (f.Kind == "game" || a.connection != nil && a.connection.CanPing()) {
		f.Games = a.games()
		f.Pings = a.connection != nil && a.connection.Status().On
		f.Kinds = append(f.Kinds, option{"game", "Game server", f.Kind == "game"})
	}
	f.Intervals = intervalOptions(f.Interval)
	if list := a.monitors.List(); f.Editing != "" && len(list) > 0 {
		f.First = list[0].Name == f.Editing
	}
	render(w, "form", f, code)
}

// monitorForm is the add and edit form, as typed.
type monitorForm struct {
	pingLimits
	Nav     nav
	Editing string // the name being edited, empty when adding

	Name, Kind, Address, Interval string
	Kinds, Intervals              []option
	Games                         []gameServers // Address is the ID of one of them for a game server.
	Pings                         bool          // They can be sorted by ping: the connection is being measured.
	ExpectStatus, ExpectText      string

	Picture       string // the file it has now, or empty
	Upload        []byte // a newly picked picture, cleaned
	RemovePicture bool
	First         bool // already at the top of the list

	// Errors, shown next to their field. Err is for the form as a whole.
	NameErr, AddressErr, IntervalErr, PictureErr, Err string
	ExpectStatusErr, ExpectTextErr                    string
}

// UploadBase64 goes into the page when the form comes back with an error.
// Browsers don't refill a file field, so the picture would have to be picked
// again.
func (f monitorForm) UploadBase64() string { return base64.StdEncoding.EncodeToString(f.Upload) }

// PictureURL is the picture to show in the form, or empty.
func (f monitorForm) PictureURL() template.URL {
	switch {
	case f.Upload != nil:
		return template.URL("data:image/png;base64," + f.UploadBase64())
	case f.Picture != "":
		return template.URL("/pictures/" + f.Picture)
	}
	return ""
}

type option struct {
	Value, Label string
	Selected     bool
}

// maxName is the longest name, in characters, that a new monitor can have.
const maxName = 100

// maxForm is the largest form the dashboard reads. The page shrinks pictures
// first, so this is only for browsers without JavaScript.
const maxForm = 10 << 20

// readForm reads a submitted form. When it can't be read at all it answers
// the request itself and returns false.
func readForm(w http.ResponseWriter, r *http.Request) (monitorForm, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	err := r.ParseMultipartForm(maxForm)
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		http.Error(w, "This picture is too big. Go back and choose one under 10 MB.", http.StatusRequestEntityTooLarge)
		return monitorForm{}, false
	}
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		http.Error(w, "The form couldn't be read.", http.StatusBadRequest)
		return monitorForm{}, false
	}
	f := monitorForm{
		Name:          r.FormValue("name"),
		Kind:          r.FormValue("kind"),
		Address:       r.FormValue("address"),
		Interval:      r.FormValue("interval"),
		ExpectStatus:  strings.TrimSpace(r.FormValue("expect-status")),
		ExpectText:    r.FormValue("expect-text"),
		RemovePicture: r.FormValue("remove-picture") != "",
	}
	if f.Kind == "game" {
		f.Address = r.FormValue("server")
	}
	raw, err := pickedPicture(r)
	if err == nil && len(raw) > 0 && !f.RemovePicture {
		f.Upload, err = cleanPicture(raw)
	}
	if err != nil {
		f.PictureErr = err.Error()
	}
	return f, true
}

// pickedPicture returns the uploaded file, or the one from the last try when
// the form came back with an error. It's empty when there's neither.
func pickedPicture(r *http.Request) ([]byte, error) {
	file, header, err := r.FormFile("picture")
	// Browsers send an empty file when nothing was picked.
	if err != nil || header.Size == 0 {
		return base64.StdEncoding.DecodeString(r.FormValue("picked"))
	}
	defer file.Close()
	return io.ReadAll(file)
}

// savePicture stores a newly picked picture and returns the file name the
// monitor should have from now on.
func (f monitorForm) savePicture(p Pictures) (string, error) {
	switch {
	case f.PictureErr != "":
		return "", &scheduler.InvalidError{Field: "picture", Err: errors.New(f.PictureErr)}
	case f.Upload != nil:
		return p.save(f.Upload)
	case f.RemovePicture:
		return "", nil
	}
	return f.Picture, nil
}

// monitor turns the form into a monitor. Only what isn't text is checked here;
// the rest is up to scheduler.Validate, so the file and the form follow the
// same rules.
func (f monitorForm) monitor() (scheduler.Monitor, error) {
	d, err := time.ParseDuration(f.Interval)
	if err != nil {
		return scheduler.Monitor{}, &scheduler.InvalidError{Field: "interval", Err: errors.New("choose an interval from the list")}
	}
	name := strings.TrimSpace(f.Name)
	// Not in scheduler.Validate, which also checks the file at the start: a longer
	// name from before keeps working.
	if name != f.Editing && utf8.RuneCountInString(name) > maxName {
		return scheduler.Monitor{}, &scheduler.InvalidError{Field: "name", Err: fmt.Errorf("use a name with at most %d characters", maxName)}
	}
	m := scheduler.Monitor{Name: name, Target: targetFrom(f.Kind, f.Address), Interval: d}
	// The page hides these two for the other types, but still sends them.
	if f.Kind != "website" {
		return m, nil
	}
	m.Expect.Text = f.ExpectText
	if f.ExpectStatus != "" {
		code, err := strconv.Atoi(f.ExpectStatus)
		if err != nil || code == 0 {
			return scheduler.Monitor{}, &scheduler.InvalidError{Field: "expect_status", Err: scheduler.ErrStatusCode}
		}
		m.Expect.Status = code
	}
	return m, nil
}

// setError puts err next to the field it's about, and returns the status
// code to answer with: 422 for bad input, 500 when saving failed.
func (f *monitorForm) setError(err error) int {
	var ie *scheduler.InvalidError
	if !errors.As(err, &ie) {
		slog.Error("save monitor", "err", err)
		f.Err = "Your change couldn't be saved: " + err.Error()
		return http.StatusInternalServerError
	}
	msg := upperFirst(ie.Err.Error()) + "."
	switch ie.Field {
	case "name":
		f.NameErr = msg
	case "target":
		f.AddressErr = msg
	case "interval":
		f.IntervalErr = msg
	case "picture":
		f.PictureErr = msg
	case "expect_status":
		f.ExpectStatusErr = msg
	case "expect_text":
		f.ExpectTextErr = msg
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

// intervalChoices are the intervals the form offers. 10s is the minimum
// (scheduler.Validate): checking more often can get the check blocked as a
// bot, which shows up as a false outage.
var intervalChoices = []time.Duration{
	10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute,
	time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

const defaultFormInterval = time.Minute

// intervalOptions lists intervalChoices with selected picked. An interval
// that isn't one of them, like 45s from a hand-edited file, is added and
// selected, so saving the form never changes it quietly.
func intervalOptions(selected string) []option {
	current, err := time.ParseDuration(selected)
	if err != nil {
		current = defaultFormInterval
	}
	var out []option
	found := false
	for _, d := range intervalChoices {
		out = append(out, option{scheduler.FormatInterval(d), every(d), d == current})
		found = found || d == current
	}
	if !found {
		out = append(out, option{scheduler.FormatInterval(current), every(current), true})
	}
	return out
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
	case "game":
		return probe.GameScheme + address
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
	case "game":
		return "game", rest
	}
	return "website", target
}
