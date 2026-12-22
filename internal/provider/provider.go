// Package provider finds out the name of the internet provider. It asks
// Cloudflare, which gets the pings anyway, and only if the user wants it.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

const (
	source = "https://1.1.1.1"
	// every is how often it's looked up again while the page is open.
	every  = 10 * time.Minute
	retry  = time.Minute
	giveUp = 8 * time.Second
)

// Provider knows the name, once it's turned on.
type Provider struct {
	ctx    context.Context // Ends when the program does.
	path   string          // Where the switch is saved.
	lookUp func(context.Context) (string, error)

	mu      sync.Mutex
	on      bool
	network string // Which network the name is about.
	name    string
	tried   time.Time
	failed  bool
	asks    int // Counts up, so a late answer about another network is left out.
}

type settings struct {
	On bool `json:"on"`
}

// New returns a Provider with its switch saved at path. It starts off.
func New(ctx context.Context, path string) *Provider {
	p := &Provider{ctx: ctx, path: path, lookUp: func(ctx context.Context) (string, error) { return lookUp(ctx, source) }}
	var s settings
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("provider setting unreadable, leaving it off", "file", path, "err", err)
		return p
	}
	p.on = s.On
	return p
}

// SetOn turns it on or off, and saves that.
func (p *Provider) SetOn(on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, err := json.Marshal(settings{on})
	if err == nil {
		err = files.Replace(p.path, data)
	}
	if err != nil {
		return fmt.Errorf("save provider setting: %w", err)
	}
	p.on = on
	p.forget()
	return nil
}

func (p *Provider) forget() {
	p.name, p.tried, p.failed = "", time.Time{}, false
	p.asks++
}

// Name returns the name, empty if it isn't known yet, and if it's turned on.
// It never waits. network is anything that changes with the network, like the
// router's address: a phone's hotspot has another provider.
func (p *Provider) Name(network string) (name string, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.on {
		return "", false
	}
	if network != p.network {
		p.network = network
		p.forget()
	}
	wait := every
	if p.failed {
		wait = retry
	}
	if now := time.Now(); now.Sub(p.tried).Abs() >= wait {
		p.tried = now
		p.asks++
		go p.load(p.asks)
	}
	return p.name, true
}

func (p *Provider) load(ask int) {
	ctx, cancel := context.WithTimeout(p.ctx, giveUp)
	defer cancel()
	name, err := p.lookUp(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	if ask != p.asks {
		return
	}
	if err != nil {
		if !p.failed && p.ctx.Err() == nil { // Once, not every minute.
			slog.Warn("look up the provider's name", "err", err)
		}
		p.failed = true
		return
	}
	p.name, p.failed = name, false
}

// lookUp asks for this connection's public address, then who it belongs to.
// The second question goes through Cloudflare's DNS to Team Cymru, which keeps
// a list of all networks. They only get the first three parts of the address.
func lookUp(ctx context.Context, source string) (string, error) {
	trace, err := get(ctx, source+"/cdn-cgi/trace")
	if err != nil {
		return "", err
	}
	var addr netip.Addr
	for line := range strings.Lines(string(trace)) {
		if ip, ok := strings.CutPrefix(strings.TrimSpace(line), "ip="); ok {
			addr, _ = netip.ParseAddr(ip)
		}
	}
	if !addr.Is4() {
		return "", errors.New("no IPv4 address in the answer")
	}
	ip := addr.As4()
	owner, err := txt(ctx, source, fmt.Sprintf("0.%d.%d.%d.origin.asn.cymru.com", ip[2], ip[1], ip[0]))
	if err != nil {
		return "", err
	}
	number, _, _ := strings.Cut(owner, " ") // A few networks have two.
	if number == "" || strings.Trim(number, "0123456789") != "" {
		return "", errors.New("odd answer about the network")
	}
	if name := known[number]; name != "" {
		return name, nil
	}
	about, err := txt(ctx, source, "AS"+number+".asn.cymru.com")
	if err != nil {
		return "", err
	}
	name := clean(about)
	if name == "" {
		return "", errors.New("the network has no name")
	}
	return name, nil
}

// known are providers whose registered name nobody uses.
var known = map[string]string{
	"55836": "Jio", "24560": "Airtel", "45609": "Airtel", "9829": "BSNL", "24309": "ACT Fibernet", "17488": "Hathway",
}

// companyWords end the part of a name that people know.
var companyWords = []string{"limited", "ltd", "pvt", "private", "llc", "inc", "ag", "gmbh", "sas", "plc", "corp", "corporation", "bv", "as"}

// clean turns "7922 | US | arin | 1997-02-14 | COMCAST-7922 - Comcast Cable
// Communications, LLC, US" into "Comcast Cable Communications".
func clean(about string) string {
	name := about[strings.LastIndex(about, "|")+1:]
	if i := strings.LastIndex(name, ","); i >= 0 {
		name = name[:i] // The country.
	}
	if _, long, ok := strings.Cut(name, " - "); ok {
		name = long
	}
	words := strings.Fields(name)
	for i, w := range words {
		if i > 0 && slices.Contains(companyWords, strings.ToLower(strings.Trim(w, ".,()"))) {
			words = words[:i]
			break
		}
	}
	name = strings.Trim(strings.Join(words, " "), " ,.")
	if r := []rune(name); len(r) > 40 {
		name = strings.TrimSpace(string(r[:40])) + "…"
	}
	return name
}

// txt looks up a TXT record over HTTPS.
func txt(ctx context.Context, source, name string) (string, error) {
	data, err := get(ctx, source+"/dns-query?type=TXT&name="+url.QueryEscape(name))
	if err != nil {
		return "", err
	}
	var answer struct {
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		}
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return "", err
	}
	for _, a := range answer.Answer {
		if a.Type == 16 { // TXT
			return strings.Trim(a.Data, `"`), nil
		}
	}
	return "", errors.New("nothing known about this network")
}

func get(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ask Cloudflare: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<16))
}
