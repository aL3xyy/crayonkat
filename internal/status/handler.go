package status

import (
	"bytes"
	"context"
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/alert"
	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/dns"
	"github.com/aL3xyy/crayonkat/internal/history"
	"github.com/aL3xyy/crayonkat/internal/online"
	"github.com/aL3xyy/crayonkat/internal/places"
	"github.com/aL3xyy/crayonkat/internal/riot"
	"github.com/aL3xyy/crayonkat/internal/routers"
	"github.com/aL3xyy/crayonkat/internal/servers"
	"github.com/aL3xyy/crayonkat/internal/tunnel"
	"github.com/aL3xyy/crayonkat/internal/update"
)

//go:embed *.html
var templateFiles embed.FS

// The headline font, JetBrains Mono. Its licence has to come with it.
//
//go:embed fonts
var fontFiles embed.FS

// templates holds every page, parsed once at startup. html/template escapes
// every value, so a monitor name can't inject HTML into a page. "path"
// escapes a name for use inside a URL path, slashes included. "units" makes
// the "ms" of "140 ms" small. "initial" stands in for a missing picture.
// "logo" is the one of a game. "pingColor", "jitterColor" and "colored" are
// for times on the Connection page.
var templates = template.Must(template.New("").
	Funcs(template.FuncMap{"path": url.PathEscape, "units": units, "initial": initial, "logo": logo, "flag": flag,
		"pingColor": pingColor, "jitterColor": jitterColor, "colored": colored, "label": update.Label, "brand": colorBrands, "mbit": mbitText,
		"half":  func(n int) int { return (n + 1) / 2 }, // How many of n rows go in the first of two columns.
		"looks": func() []look { return looks }, "colors": func() []swatch { return colors }}).
	ParseFS(templateFiles, "*.html"))

// Options changes what the pages offer.
type Options struct {
	// ShowLinks turns on "Visit site" links for http(s) monitors. It's off by
	// default because anyone who can see the page would see those addresses.
	ShowLinks bool
	// Monitors turns the dashboard on, and needs Alerts too. There's no login
	// yet, so only set it when the server listens on loopback, where only this
	// machine can reach it.
	Monitors *Monitors
	// Alerts is what the dashboard's Alerts page changes.
	Alerts *alert.Control
	// Pictures is the folder with the monitors' pictures.
	Pictures Pictures
	// History adds long-term uptime, outages and a 24-hour chart to the
	// details pages.
	History *history.DB
	// Saving says if checks can't be saved, for a line in the dashboard. Nil
	// means nobody knows.
	Saving Saving
	// Version and Folder, where everything is saved, show up in the dashboard.
	Version, Folder string
	// Changelog is CHANGELOG.md, for the release notes in the settings.
	Changelog string
	// Notices are the licenses of what CrayonKat contains from others.
	Notices string
	// Updates fills the settings: the switch, Check now, and the popup
	// when a newer release is out. Nil for a build between tags, which
	// never looks.
	Updates Updates
	// Install adds an Install button next to a newer release. Nil where
	// CrayonKat can't replace itself, which leaves a download link.
	Install Install
	// Internet adds the internet check's switch to the settings, and a line
	// to the dashboard while this machine is offline. Nil when there are no
	// hosts to test.
	Internet Internet
	// DNS switches it on the DNS page. Nil where it can't be changed.
	DNS DNS
	// Tunnel has the modes there that send all traffic another way. Nil where
	// that doesn't work.
	Tunnel Tunnel
	// Background adds the switch for running on without the window. Nil where
	// there's no window.
	Background Background
	// Connection fills the Connection page. Nil means there's none.
	Connection Connection
	// Servers are the game servers that page offers.
	Servers Servers
	// Riot says what's wrong with Valorant. Nil means nobody asks.
	Riot Riot
	// Provider knows the name of the internet provider. Nil means nobody asks.
	Provider Provider
	// Near knows which of Cloudflare's cities answers the pings. Nil means nobody asks.
	Near Near
	// Home knows about where this connection is. Nil means nobody asks.
	Home Home
	// Routers knows the routers on the way to a game server. Nil means nobody asks.
	Routers Routers
	// Router knows what the router calls itself. Nil means nobody asks.
	Router Router
	// Net Fusion uses several connections at once. Nil means there's no such page.
	Fusion Fusion
	// Menu has the pages pinned to the top, and if the cat is shown. Nil means the usual ones, and
	// changes last until CrayonKat stops.
	Menu *Menu
}

// Saving is what the dashboard needs from history.Writer.
type Saving interface {
	Trouble() (since time.Time, err error)
}

// Internet is what the dashboard needs from online.Checker.
type Internet interface {
	Status() online.Status
	SetOn(on bool) error
}

// Background is whether CrayonKat keeps running when its window is closed.
type Background interface {
	On() bool
	SetOn(on bool) error
}

// Connection is what the dashboard needs from connection.Watch.
type Connection interface {
	Status() connection.Status
	SetOn(on bool) error
	Add(id string) error
	Remove(id string) error
	Pick(id string) error
	SetFollow(on bool) error
	SetGoogle(on bool) error
	SetOnRoute(on bool) error
	CheckWay(ctx context.Context, id string, full bool) error
	Recent(id string) (pings []connection.Ping, last int64)
	CanPing() bool
	Once(ctx context.Context, list []servers.Server) (map[string]time.Duration, error)
	Try(ctx context.Context, list []servers.Server) ([]connection.Trial, error)
	Checkup(ctx context.Context, busy bool, step func(connection.Step)) (connection.Checkup, error)
}

// Provider is what the dashboard needs from provider.Provider.
type Provider interface {
	Name(network string) (name string, on bool)
	SetOn(on bool) error
}

// Near is what the dashboard needs from provider.Near.
type Near interface{ City(network string) string }

// Home is what the dashboard needs from provider.Home.
type Home interface {
	Where(network string) (at *places.Spot, city string, looking bool)
}

// Routers is what the dashboard needs from routers.Book.
type Routers interface {
	Look(addrs, way []netip.Addr, goal string)
	Get(addr netip.Addr) (facts routers.Facts, asked bool)
}

// Router is what the dashboard needs from provider.Router.
type Router interface {
	Model(router netip.Addr, network string) string
}

// Servers is what the dashboard needs from servers.Catalog.
type Servers interface {
	List() []servers.Server
	Refresh(ctx context.Context) error
}

// DNS is what the dashboard needs from dns.Switch.
type DNS interface {
	Status() dns.Status
	Pick(id string) error
	SetMode(m dns.Mode) error
	Compare(ctx context.Context) error
	Add(t dns.Typed) (id string, err error)
	Remove(id string) error
	ClearCache() error
	Forget()
}

// Tunnel is what the dashboard needs from tunnel.Switch.
type Tunnel interface {
	Status() tunnel.Status
	SetMode(m tunnel.Mode, accept bool) error
	Stop(then func() error)
	Forget()
}

// Riot is what the dashboard needs from riot.Status.
type Riot interface {
	Notices(servers []string) []riot.Notice
}

// Updates is what the dashboard needs from update.Watcher.
type Updates interface {
	Status() update.Status
	SetOn(on bool) error
	CheckNow(ctx context.Context) error
}

// Install is what the dashboard needs from update.Installer.
type Install interface {
	Start() error
	Progress() update.Progress
}

// nav is what the menu and the top bar need.
type nav struct {
	Pages []navPage // For the sidebar and the tabs at the top.
	// Admin shows the menu: the dashboard is on, and the visitor may open it.
	Admin bool
	// Version goes in the footer of dashboard pages, for bug reports. It's
	// empty for strangers: a version tells them which bugs to try.
	Version string
	// Settings is only for someone at this machine.
	Settings *settingsMenu
}

// Handler serves the status page at GET /, each monitor's details at
// GET /m/{name}, and the dashboard under /admin when it's on. Anything else is
// a 404 (or 405 for other methods), so the pages don't show up on random paths.
func Handler(store *Store, opts Options) http.Handler {
	if opts.Menu == nil {
		opts.Menu = NewMenu("")
	}
	var a *admin // Nil when the dashboard is off.
	if opts.Monitors != nil {
		a = newAdmin(store, opts)
	}
	mux := http.NewServeMux()
	statusPage := func(n nav) page {
		p := buildPage(store.Snapshot(), time.Now(), opts.ShowLinks)
		p.Nav, p.Cat = n, opts.Menu.cat(drawing)
		return p
	}
	var strangers shared
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if a != nil && fromThisMachine(r) {
			render(w, "status", statusPage(a.publicNav(w, r)), http.StatusOK)
			return
		}
		strangers.serve(w, r, func() ([]byte, error) { return build("status", statusPage(nav{})) })
	})
	mux.HandleFunc("GET /m/{name}", detailHandler(store, opts, a))
	mux.HandleFunc("GET /fonts/{file}", func(w http.ResponseWriter, r *http.Request) {
		// The page reloads every 30 seconds, the font never changes. A new
		// version of it needs a new file name.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFileFS(w, r, fontFiles, "fonts/"+r.PathValue("file"))
	})
	mux.HandleFunc("GET /pictures/{file}", opts.Pictures.serve)
	// Only for whoever runs CrayonKat. It names versions, which a stranger could
	// use to look for known holes.
	if opts.Notices != "" {
		mux.HandleFunc("GET /licenses", func(w http.ResponseWriter, r *http.Request) {
			if !fromThisMachine(r) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader(opts.Notices))
		})
	}
	if a != nil {
		h := a.handler()
		mux.Handle("/admin", h)
		mux.Handle("/admin/", h)
	}
	if a != nil {
		return ownName(noBody(mux))
	}
	return noBody(mux)
}

// publicNav is the top bar of the pages everyone may see. Only someone at this
// machine gets the menu and the settings, and with it the version.
func (a *admin) publicNav(w http.ResponseWriter, r *http.Request) nav {
	if a == nil || !fromThisMachine(r) {
		return nav{}
	}
	noFrames(w)
	return a.nav(r, "status")
}

// render answers with a page.
func render(w http.ResponseWriter, name string, data any, code int) {
	page, err := build(name, data)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	send(w, page, code)
}

// build runs a template into memory first. If it fails halfway, the visitor
// gets a clean 500 instead of half a page marked 200 OK.
func build(name string, data any) ([]byte, error) {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name, data); err != nil {
		slog.Error("render page", "page", name, "err", err)
		return nil, err
	}
	return buf.Bytes(), nil
}

func send(w http.ResponseWriter, page []byte, code int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// A second CrayonKat on this machine looks for it, to tell who has the port.
	w.Header().Set("Server", "CrayonKat")
	w.WriteHeader(code)
	// A failed write only means the visitor went away; nothing to do.
	_, _ = w.Write(page)
}
