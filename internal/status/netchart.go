package status

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
)

// This file is the ping chart on the Connection page. The page draws it, so
// it can show the numbers under the mouse.

// spikeOver is how much more than usual a ping has to take to be a spike.
const spikeOver = 50.0 // ms

// netRange is how far back the chart goes.
type netRange struct {
	step   time.Duration // What one point stands for.
	points int
}

// The 10 minutes come from memory, with a point for every second.
var netRanges = map[string]netRange{
	"day":   {10 * time.Minute, 24 * 6},
	"month": {4 * time.Hour, 30 * 6},
}

// netPoint is one point of the chart. Times are in ms.
type netPoint struct {
	Average *float64 `json:"avg"` // Nil if nothing came back.
	Worst   float64  `json:"worst"`
	Lost    float64  `json:"lost"` // Percent
}

type netChart struct {
	Places []netPlace  `json:"places"` // What can be picked.
	Place  string      `json:"place"`
	End    int64       `json:"end"`    // Unix seconds, where the last point ends.
	Step   int64       `json:"step"`   // Seconds a point stands for.
	Points []*netPoint `json:"points"` // Oldest first. Nil if nobody measured then.
	Usual  float64     `json:"usual"`  // The ping in the middle.
	Limit  float64     `json:"limit"`  // Over this it's a spike.
	// The sums above the chart.
	Average float64 `json:"average"`
	Worst   float64 `json:"worst"`
	Lost    float64 `json:"lost"`
	Spikes  int     `json:"spikes"`
}

type netPlace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// connectionChart answers with the pings of a place. One that isn't watched
// anymore, or none, means the picked server.
func (a *admin) connectionChart(w http.ResponseWriter, r *http.Request) {
	s := a.connection.Status()
	if !s.On || s.Err != nil {
		http.Error(w, "Not measuring.", http.StatusNotFound)
		return
	}
	c := netChart{Places: []netPlace{{connection.RouterID, "Your router"}, {connection.InternetID, "Internet"}}, Place: connection.InternetID}
	for _, b := range s.Servers {
		c.Places = append(c.Places, netPlace{b.Server.ID, b.Server.Name()})
		if b.Picked {
			c.Place = b.Server.ID
		}
	}
	if id := r.FormValue("place"); slices.ContainsFunc(c.Places, func(p netPlace) bool { return p.ID == id }) {
		c.Place = id
	}
	if span, ok := netRanges[r.FormValue("range")]; ok {
		if err := a.longChart(r.Context(), &c, span, time.Now()); err != nil {
			slog.Error("read the ping chart", "err", err)
			http.Error(w, "The history couldn't be read.", http.StatusInternalServerError)
			return
		}
	} else {
		c.recent(a.connection.Recent(c.Place))
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(c)
}

func inMs(d time.Duration) float64 {
	return math.Round(float64(d)/float64(time.Millisecond)*10) / 10
}

// recent fills the chart with single pings.
func (c *netChart) recent(pings []connection.Ping, last int64) {
	c.End, c.Step = last, 1
	for _, p := range pings {
		if p == connection.NotMeasured {
			c.Points = append(c.Points, nil)
			continue
		}
		rtt, ok := p.RTT()
		if !ok {
			c.Points = append(c.Points, &netPoint{Lost: 100})
			continue
		}
		ms := inMs(rtt)
		c.Points = append(c.Points, &netPoint{Average: &ms, Worst: ms})
	}
	n := connection.Sum(pings)
	c.sums(n.Average, n.Highest, n.Measured, n.Lost)
}

func (a *admin) longChart(ctx context.Context, c *netChart, span netRange, now time.Time) error {
	c.Step = int64(span.step / time.Second)
	c.End = (now.Unix()/c.Step + 1) * c.Step
	c.Points = make([]*netPoint, span.points)
	if a.history == nil {
		return nil
	}
	start := c.End - int64(span.points)*c.Step
	parts, err := a.history.NetParts(ctx, c.Place, time.Unix(start, 0), span.step)
	if err != nil {
		return err
	}
	var total, worst time.Duration
	sent, lost := 0, 0
	for _, p := range parts {
		i := (p.Start.Unix() - start) / c.Step
		if i < 0 || i >= int64(len(c.Points)) || p.Sent == 0 {
			continue // From before the clock was set back.
		}
		point := &netPoint{Worst: inMs(p.Worst), Lost: lostPercent(p.Lost, p.Sent)}
		if p.Lost < p.Sent {
			ms := inMs(p.Average)
			point.Average = &ms
		}
		c.Points[i] = point
		total += p.Average * time.Duration(p.Sent-p.Lost)
		worst = max(worst, p.Worst)
		sent, lost = sent+p.Sent, lost+p.Lost
	}
	c.sums(total/time.Duration(max(sent-lost, 1)), worst, sent, lost)
	return nil
}

func lostPercent(part, all int) float64 {
	return math.Round(float64(part)/float64(max(all, 1))*1000) / 10
}

// sums fills in what's written above the chart. The points have to be there.
func (c *netChart) sums(average, worst time.Duration, sent, lost int) {
	c.Average, c.Worst, c.Lost = inMs(average), inMs(worst), lostPercent(lost, sent)
	var usual []float64
	for _, p := range c.Points {
		if p != nil && p.Average != nil {
			usual = append(usual, *p.Average)
		}
	}
	if len(usual) == 0 {
		return
	}
	// The middle one. Spikes would pull an average up, and hide themselves.
	slices.Sort(usual)
	c.Usual = usual[len(usual)/2]
	c.Limit = c.Usual + spikeOver
	before := false
	for _, p := range c.Points {
		now := p != nil && p.Worst > c.Limit
		// Three slow seconds in a row are one spike. A longer part counts
		// for itself, nobody knows if its spike was the one before.
		if now && (!before || c.Step > 1) {
			c.Spikes++
		}
		before = now
	}
}
