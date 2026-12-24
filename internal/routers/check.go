package routers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/aL3xyy/crayonkat/internal/places"
)

const (
	// globalping lets computers all over the world ping an address. It's free
	// without an account for 250 of them per hour.
	globalping = "https://api.globalping.io/v1/measurements"
	// fromCities, inCity and atOnce keep a route under that: at most 100.
	fromCities = 5
	inCity     = 2
	atOnce     = 10
	// checkFor is how long the pings may take, and askEvery how often it asks if
	// they're done.
	checkFor = 25 * time.Second
	askEvery = 2 * time.Second
	// closeBy is the ping in ms that's fast enough to name a city. In 3 ms light
	// gets 300 km far and back, and a real line is never straight.
	closeBy = 3
	// farAway is the one that says nothing useful anymore.
	farAway = 15
)

// Check is what came back when computers in other cities pinged a router.
type Check struct {
	Done    bool      `json:"done"`
	At      time.Time `json:"at,omitzero"`
	Replies []Reply   `json:"replies,omitempty"` // One for each city, the fastest first.
}

// Reply is the fastest answer to the computers in one city.
type Reply struct {
	City string `json:"city"`
	Code string `json:"code,omitempty"` // Of its country.
	places.Spot
	MS float64 `json:"ms"` // 0 if none of them got an answer.
}

// closest is the fastest reply. ok is false if there's none, or if two of them
// can't both be true: then one of the computers isn't where it says.
func (c Check) closest() (r Reply, ok bool) {
	if len(c.Replies) == 0 || c.Replies[0].MS == 0 {
		return Reply{}, false
	}
	return c.Replies[0], !c.contradicts()
}

func (c Check) contradicts() bool {
	for i, a := range c.Replies {
		for _, b := range c.Replies[:i] {
			if a.MS > 0 && b.MS > 0 && places.Distance(a.Spot, b.Spot) > 100*(a.MS+b.MS)+sameCity {
				return true
			}
		}
	}
	return false
}

// rulesOut says if a router at a spot couldn't have answered that fast, and
// which reply shows it.
func (c Check) rulesOut(at places.Spot) (Reply, bool) {
	if _, ok := c.closest(); !ok {
		return Reply{}, false
	}
	for _, r := range c.Replies {
		if r.MS > 0 && places.Distance(r.Spot, at) > 100*r.MS+sameCity {
			return r, true
		}
	}
	return Reply{}, false
}

// around is how many km away from it a router can be, as text.
func (r Reply) around() string { return fmt.Sprintf("%.0f", max(math.Ceil(r.MS*10)*10, 50)) }

// says is what the pings mean, for people.
func (c Check) says() string {
	r, ok := c.closest()
	switch {
	case !c.Done:
		return ""
	case !ok && r.MS > 0:
		return "Computers in other cities pinged this router, but their results contradict each other, so CrayonKat does not use them."
	case !ok:
		return "It did not respond to pings from other cities, so CrayonKat could not verify the location this way."
	}
	if r.MS > farAway {
		return fmt.Sprintf("Computers in other cities pinged this router, but could not confirm where it is. The fastest reply, from %s, took %s ms. Replies can take a long way back, so a slow one does not show where a router is.", r.City, trim(r.MS))
	}
	said := fmt.Sprintf("Computers in other cities pinged this router. The fastest reply came from %s in %s ms, so it is within about %s km of there.", r.City, trim(r.MS), r.around())
	if r.MS > closeBy {
		said += " That is too far to name the city."
	}
	return said
}

// check lets computers in some cities ping an address, and asks every so often
// if they're done.
func check(ctx context.Context, source string, every time.Duration, addr netip.Addr, cities []string) ([]Reply, error) {
	type from struct {
		Magic string `json:"magic"` // The name of a place, whatever kind it is.
		Limit int    `json:"limit"`
	}
	question := struct {
		Type      string         `json:"type"`
		Target    string         `json:"target"`
		Locations []from         `json:"locations"`
		Options   map[string]int `json:"measurementOptions"`
	}{Type: "ping", Target: addr.String(), Options: map[string]int{"packets": 4}}
	for _, c := range cities {
		question.Locations = append(question.Locations, from{c, inCity})
	}
	body, err := json.Marshal(question)
	if err != nil {
		return nil, err
	}
	var started struct {
		ID string `json:"id"`
	}
	code, err := talk(ctx, http.MethodPost, source, body, &started)
	if code == http.StatusUnprocessableEntity {
		return nil, nil // Nobody has a computer in these cities.
	}
	if err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("pings from other cities: %w", ctx.Err())
		case <-time.After(every):
		}
		var answer struct {
			Status  string `json:"status"`
			Results []struct {
				Probe struct {
					City string  `json:"city"`
					Code string  `json:"country"`
					Lat  float64 `json:"latitude"`
					Lon  float64 `json:"longitude"`
				} `json:"probe"`
				Result struct {
					Stats struct {
						Min *float64 `json:"min"`
					} `json:"stats"`
				} `json:"result"`
			} `json:"results"`
		}
		if _, err := talk(ctx, http.MethodGet, source+"/"+started.ID, nil, &answer); err != nil {
			return nil, err
		}
		if answer.Status == "in-progress" {
			continue
		}
		var list []Reply
		for _, x := range answer.Results {
			r := Reply{City: x.Probe.City, Code: codeOf(x.Probe.Code), Spot: places.Spot{Lat: x.Probe.Lat, Lon: x.Probe.Lon}}
			if x.Result.Stats.Min != nil {
				r.MS = max(*x.Result.Stats.Min, 0)
			}
			if !r.Valid() || r.City == "" || len(r.City) > 60 {
				continue
			}
			// A slow one only took a longer way, so the fastest counts.
			i := slices.IndexFunc(list, func(o Reply) bool { return o.City == r.City })
			if i < 0 {
				list = append(list, r)
			} else if r.MS > 0 && (list[i].MS == 0 || r.MS < list[i].MS) {
				list[i] = r
			}
		}
		slices.SortStableFunc(list, func(a, b Reply) int {
			if (a.MS == 0) != (b.MS == 0) {
				return cmp.Compare(b.MS, a.MS)
			}
			return cmp.Compare(a.MS, b.MS)
		})
		return list, nil
	}
}

func talk(ctx context.Context, method, url string, body []byte, answer any) (code int, err error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "crayonkat")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return resp.StatusCode, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(answer); err != nil {
		return resp.StatusCode, fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	return resp.StatusCode, nil
}
