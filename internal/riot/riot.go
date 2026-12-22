// Package riot reads what Riot says about problems with Valorant. Its servers
// don't answer pings, so this is the only way to know when they're the problem.
package riot

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// The file behind Riot's own status page. It needs no key, but it isn't
	// documented either, so it can change or go away.
	source = "https://valorant.secure.dyn.riotcdn.net/channels/public/x/status/"
	// Every is how often a region is asked for, while somebody looks.
	every = 5 * time.Minute
	// After a failure it's tried again sooner.
	retry = time.Minute
	// tooOld is when an answer isn't shown anymore. A problem from an hour
	// ago may be long fixed.
	tooOld  = 15 * time.Minute
	giveUp  = 8 * time.Second
	maxSize = 1 << 20
	maxText = 300 // Letters of a text.
)

// Level is how bad it is.
type Level int

const (
	Info Level = iota
	Warning
	Critical
)

// Notice is one problem or maintenance.
type Notice struct {
	ID      int64
	Region  string // Like "eu", for the link.
	Title   string
	Text    string    // What Riot said last. Can be empty.
	Since   time.Time // Zero if it hasn't started.
	Level   Level
	Planned bool // Maintenance that hasn't started.

	// The cities it's about, as server IDs. Nil if that isn't clear.
	only []string
}

// regionOf says which region a city plays in, by the server's ID in our list.
var regionOf = map[string]string{
	"valorant-atlanta": "na", "valorant-chicago": "na", "valorant-dallas": "na", "valorant-ncalifornia": "na",
	"valorant-oregon": "na", "valorant-virginia": "na",
	"valorant-mexico": "latam", "valorant-santiago": "latam",
	"valorant-saopaulo": "br",
	"valorant-capetown": "eu", "valorant-dubai": "eu", "valorant-frankfurt": "eu", "valorant-london": "eu",
	"valorant-madrid": "eu", "valorant-paris": "eu", "valorant-stockholm": "eu", "valorant-warsaw": "eu",
	"valorant-hongkong": "ap", "valorant-mumbai": "ap", "valorant-singapore": "ap", "valorant-sydney": "ap",
	"valorant-tokyo": "ap",
	"valorant-seoul": "kr",
}

// oneCity is the title Riot uses when only one city has the problem.
const oneCity = "Game Server Unavailable"

// cities are the names Riot uses in the text of those. The ID is empty if it's
// not in our list. A name that's missing here is no problem, see placesIn.
var cities = map[string]string{
	"Atlanta": "valorant-atlanta", "Chicago": "valorant-chicago", "Dallas": "valorant-dallas",
	"Mexico City": "valorant-mexico", "Santiago": "valorant-santiago", "Cape Town": "valorant-capetown",
	"Dubai": "valorant-dubai", "Frankfurt": "valorant-frankfurt", "London": "valorant-london",
	"Madrid": "valorant-madrid", "Paris": "valorant-paris", "Stockholm": "valorant-stockholm",
	"Warsaw": "valorant-warsaw", "Hong Kong": "valorant-hongkong", "Mumbai": "valorant-mumbai",
	"Singapore": "valorant-singapore", "Sydney": "valorant-sydney", "Tokyo": "valorant-tokyo",
	"São Paulo": "valorant-saopaulo", "Sao Paulo": "valorant-saopaulo", "Seoul": "valorant-seoul",
	"Bahrain": "", "Istanbul": "", "Miami": "", "Bogotá": "", "Bogota": "", "Manila": "",
}

// Status keeps what Riot said last. It only asks while the Connection page is
// open and not minimized.
type Status struct {
	ctx context.Context // Ends when the program does.
	get func(ctx context.Context, region string) ([]byte, error)

	mu      sync.Mutex
	regions map[string]*region
}

type region struct {
	notices []Notice
	loaded  time.Time
	tried   time.Time
	failed  bool // The last try.
	busy    bool
}

// New returns a Status that asks Riot until ctx is done.
func New(ctx context.Context) *Status {
	return &Status{ctx: ctx, get: get, regions: map[string]*region{}}
}

// Notices returns what's wrong for the given servers, the worst first. It
// never waits: if the answer is old, a new one is there a moment later. An
// empty list can also mean that nobody knows.
func (s *Status) Notices(servers []string) []Notice {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var list []Notice
	var asked []string
	for _, id := range servers {
		name := regionOf[id]
		if name == "" || slices.Contains(asked, name) {
			continue
		}
		asked = append(asked, name)
		r := s.regions[name]
		if r == nil {
			r = &region{}
			s.regions[name] = r
		}
		wait := every
		if r.failed {
			wait = retry
		}
		if !r.busy && now.Sub(r.tried).Abs() >= wait {
			r.busy, r.tried = true, now
			go s.load(name, r)
		}
		if now.Sub(r.loaded).Abs() >= tooOld {
			continue
		}
		for _, n := range r.notices {
			// The same problem is often listed in several regions.
			if elsewhere(n, servers) || slices.ContainsFunc(list, func(o Notice) bool { return o.ID == n.ID }) {
				continue
			}
			list = append(list, n)
		}
	}
	slices.SortStableFunc(list, func(a, b Notice) int {
		return cmp.Or(cmp.Compare(b.Level, a.Level), b.Since.Compare(a.Since))
	})
	return list
}

// elsewhere says if a notice is only about cities nobody added.
func elsewhere(n Notice, servers []string) bool {
	return n.only != nil && !slices.ContainsFunc(n.only, func(id string) bool { return slices.Contains(servers, id) })
}

// placesIn reads the cities at the end of a text like "... unavailable while
// we investigate an issue: Dubai, Bahrain". Nil if there's one word it doesn't
// know: better to show too much than to hide a problem from who has it.
func placesIn(text string) []string {
	i := strings.LastIndex(text, ":")
	if i < 0 {
		return nil
	}
	var ids []string
	for _, name := range strings.Split(strings.ReplaceAll(text[i+1:], " and ", ","), ",") {
		name = strings.Trim(name, " .\n")
		if name == "" {
			continue
		}
		id, known := cities[name]
		if !known {
			return nil
		}
		ids = append(ids, id)
	}
	return ids
}

func (s *Status) load(name string, r *region) {
	ctx, cancel := context.WithTimeout(s.ctx, giveUp)
	defer cancel()
	data, err := s.get(ctx, name)
	var notices []Notice
	if err == nil {
		notices, err = read(data, name, time.Now())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r.busy = false
	if err != nil {
		if !r.failed && s.ctx.Err() == nil { // Once, not every minute.
			slog.Warn("can't read Riot's status", "region", name, "err", err)
		}
		r.failed = true
		return
	}
	r.failed, r.loaded, r.notices = false, time.Now(), notices
}

type translation struct {
	Locale  string `json:"locale"`
	Content string `json:"content"`
}

type entry struct {
	ID        int64         `json:"id"`
	Created   time.Time     `json:"created_at"`
	Archive   *time.Time    `json:"archive_at"`
	Titles    []translation `json:"titles"`
	Platforms []string      `json:"platforms"`
	Severity  string        `json:"incident_severity"`
	Phase     string        `json:"maintenance_status"`
	Updates   []struct {
		Created      time.Time     `json:"created_at"`
		Publish      bool          `json:"publish"`
		Translations []translation `json:"translations"`
	} `json:"updates"`
}

// notPC are the platforms Riot names besides Windows. One that isn't here is
// shown, it could be a new word for a PC.
var notPC = []string{"macos", "android", "ios", "ps4", "ps5", "xbone", "xbox", "xbsx", "switch"}

// read takes the notices for PCs out of Riot's file.
func read(data []byte, name string, now time.Time) ([]Notice, error) {
	var file struct {
		// Pointers, to tell an empty list from a file that has changed.
		Maintenances *[]entry `json:"maintenances"`
		Incidents    *[]entry `json:"incidents"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("read status: %w", err)
	}
	if file.Maintenances == nil || file.Incidents == nil {
		return nil, errors.New("read status: it looks different than it used to")
	}
	for _, e := range slices.Concat(*file.Incidents, *file.Maintenances) {
		if e.ID == 0 || e.Created.IsZero() || english(e.Titles) == "" || len(e.Platforms) == 0 {
			return nil, errors.New("read status: a message looks different than it used to")
		}
	}
	var list []Notice
	add := func(e entry, maintenance bool) {
		if e.Archive != nil && e.Archive.Before(now) || maintenance && e.Phase == "complete" ||
			!slices.ContainsFunc(e.Platforms, func(p string) bool { return !slices.Contains(notPC, p) }) {
			return
		}
		n := Notice{ID: e.ID, Region: name, Title: short(english(e.Titles)), Since: e.Created}
		if maintenance && e.Phase == "scheduled" {
			// It only says when the message was written.
			n.Planned, n.Since = true, time.Time{}
		}
		switch e.Severity {
		case "critical":
			n.Level = Critical
		case "warning":
			n.Level = Warning
		}
		var newest time.Time
		for _, u := range e.Updates {
			if text := english(u.Translations); u.Publish && text != "" && !u.Created.Before(newest) {
				newest, n.Text = u.Created, text
			}
		}
		if n.Title == oneCity {
			n.only = placesIn(n.Text)
		}
		n.Text = short(n.Text)
		list = append(list, n)
	}
	for _, e := range *file.Incidents {
		add(e, false)
	}
	for _, e := range *file.Maintenances {
		add(e, true)
	}
	return list, nil
}

// english returns the English text, or the first one if there's none.
func english(list []translation) string {
	for _, t := range list {
		if t.Locale == "en_US" {
			return strings.TrimSpace(t.Content)
		}
	}
	if len(list) > 0 {
		return strings.TrimSpace(list[0].Content)
	}
	return ""
}

func short(s string) string {
	if r := []rune(s); len(r) > maxText {
		return string(r[:maxText]) + "…"
	}
	return s
}

func get(ctx context.Context, name string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source+name+".json", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "CrayonKat")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("riot answered %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err == nil && len(data) > maxSize {
		err = errors.New("status is too big")
	}
	return data, err
}
