package status

import (
	"fmt"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/riot"
)

// riotNotice is a problem with Valorant on the Connection page, in Riot's own
// words.
type riotNotice struct {
	ID          string
	Title, Text string
	Since       string
	State, Word string
	Region      string
	URL         string // Riot's own page for the region.
}

// riotRegions are named like on Riot's page.
var riotRegions = map[string]string{"ap": "Asia Pacific", "br": "Brazil", "eu": "Europe", "kr": "Korea",
	"latam": "Latin America", "na": "North America"}

func (a *admin) riotNotices(list []connection.Box) []riotNotice {
	if a.riot == nil {
		return nil
	}
	var ids []string
	for _, b := range list {
		ids = append(ids, b.Server.ID)
	}
	now := time.Now()
	var out []riotNotice
	for _, n := range a.riot.Notices(ids) {
		v := riotNotice{ID: fmt.Sprint(n.ID), Title: n.Title, Text: n.Text, State: "waiting", Word: "Notice",
			Region: riotRegions[n.Region], URL: "https://status.riotgames.com/valorant?region=" + n.Region + "&locale=en_US"}
		if !n.Since.IsZero() {
			since := n.Since.In(now.Location())
			v.Since = outageTime(since, now)
			if since.Year() != now.Year() {
				v.Since = since.Format("Jan 2, 2006")
			}
		}
		switch {
		case n.Planned:
			v.Word = "Planned"
		case n.Level == riot.Critical:
			v.State, v.Word = "down", "Major problem"
		case n.Level == riot.Warning:
			v.State, v.Word = "degraded", "Problem"
		}
		out = append(out, v)
	}
	return out
}

// RiotSet changes with every word of the notices, then the page puts them in
// again.
func (p connectionPage) RiotSet() string {
	var b strings.Builder
	for _, n := range p.Riot {
		fmt.Fprint(&b, n.ID, n.Title, n.Text, n.Since, n.Word, n.Region)
	}
	return b.String()
}
