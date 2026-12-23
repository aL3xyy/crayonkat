package status

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/aL3xyy/crayonkat/internal/connection"
	"github.com/aL3xyy/crayonkat/internal/history"
)

// This file is "Best time to play" on the Connection page: how the ping to a
// server is at each time of the day.

const (
	bestDays = 30
	// bestStep is short enough for every time zone. The history starts its
	// parts in UTC, and Nepal is 5:45 ahead of that.
	bestStep = 15 * time.Minute
	dayParts = 6
	// halfHour is how many pings a time of the day needs on one day to count.
	halfHour = 30 * connection.PerMinute
	// enoughDays is how many days two times of the day need to be compared.
	enoughDays = 5
	// samePing is how close two pings are for the days to decide. Nobody
	// feels 2 ms.
	samePing = 2 * time.Millisecond
	// sameDays is a difference in the share of bad days that means nothing.
	sameDays = 0.1
)

type bestTime struct {
	Name       string // Of the server.
	Lead, Note string
	Low, High  *pingRecord // Nil if nothing came back in 30 days.
	Parts      []dayPart
	Days       []dayRow // The last 7, newest first.
}

type pingRecord struct{ Ping, When string }

// dayPart is four hours of the day, over all days.
type dayPart struct {
	From  string // "8 PM"
	Hours string // "8 PM to 12 AM"
	Bad   int    // Days with a spike or lost pings.
	Days  int    // Days it was measured on.
	Worst bool

	usual time.Duration
}

// Height is the share of bad days in percent. It's not compared to the
// others, or one bad day in 30 would look like a full bar.
func (p dayPart) Height() int { return 100 * p.Bad / max(p.Days, 1) }

func (p dayPart) share() float64 { return float64(p.Bad) / float64(max(p.Days, 1)) }

type dayRow struct {
	Day                          string
	Low, LowWhen, High, HighWhen string
}

// bestPart is one time of one day.
type bestPart struct {
	sent, lost int
	worst      time.Duration
}

// bestTimes sorts 15-minute parts by the clock of now's time zone.
func bestTimes(parts []history.NetPart, now time.Time) bestTime {
	var res bestTime
	var all []time.Duration
	byPart := make([][]time.Duration, dayParts)
	blocks := make([]map[string]*bestPart, dayParts)
	for i := range blocks {
		blocks[i] = map[string]*bestPart{}
	}
	type day struct{ low, high history.NetPart }
	days := map[string]*day{}
	var low, high history.NetPart
	for _, p := range parts {
		t := p.Start.In(now.Location())
		date, i := t.Format(time.DateOnly), t.Hour()/(24/dayParts)
		b := blocks[i][date]
		if b == nil {
			b = &bestPart{}
			blocks[i][date] = b
		}
		b.sent, b.lost, b.worst = b.sent+p.Sent, b.lost+p.Lost, max(b.worst, p.Worst)
		if p.Lost >= p.Sent {
			continue // Nothing came back.
		}
		all = append(all, p.Average)
		byPart[i] = append(byPart[i], p.Average)
		d := days[date]
		if d == nil {
			d = &day{p, p}
			days[date] = d
		}
		if low.Best == 0 {
			low, high = p, p
		}
		for _, r := range []struct{ low, high *history.NetPart }{{&low, &high}, {&d.low, &d.high}} {
			if p.Best < r.low.Best {
				*r.low = p
			}
			if p.Worst > r.high.Worst {
				*r.high = p
			}
		}
	}
	limit := middle(all) + time.Duration(spikeOver)*time.Millisecond
	for i, dates := range blocks {
		hours := 24 / dayParts
		p := dayPart{From: hourText(i * hours), Hours: hourText(i*hours) + " to " + hourText((i+1)*hours), usual: middle(byPart[i])}
		for _, b := range dates {
			if b.sent < halfHour {
				continue
			}
			p.Days++
			// One lost ping in 100 is where the chart gets red too.
			if b.worst > limit || lostPercent(b.lost, b.sent) >= 1 {
				p.Bad++
			}
		}
		res.Parts = append(res.Parts, p)
	}
	res.Lead, res.Note = compareTimes(res.Parts)
	if low.Best > 0 {
		at := func(p history.NetPart) string { return p.Start.In(now.Location()).Format("Jan 2, 3 PM") }
		res.Low, res.High = &pingRecord{shortTime(low.Best), at(low)}, &pingRecord{shortTime(high.Worst), at(high)}
	}
	for i := range 7 {
		date := now.AddDate(0, 0, -i)
		row := dayRow{Day: date.Format("Mon"), Low: "–", High: "–"}
		if d := days[date.Format(time.DateOnly)]; d != nil {
			clock := func(p history.NetPart) string { return p.Start.In(now.Location()).Format("3 PM") }
			row.Low, row.LowWhen = shortTime(d.low.Best), clock(d.low)
			row.High, row.HighWhen = shortTime(d.high.Worst), clock(d.high)
		}
		res.Days = append(res.Days, row)
	}
	return res
}

// compareTimes picks the time with the lowest usual ping. If some are within
// 2 ms, it's the one with the fewest bad days. About the same there too: the
// later one, because nobody wants to be sent to the middle of the night over
// one bad day. The worst is the other way round.
func compareTimes(parts []dayPart) (lead, note string) {
	var known []*dayPart
	for i := range parts {
		if p := &parts[i]; p.Days >= enoughDays {
			known = append(known, p)
		}
	}
	if len(known) < 2 {
		return "Not enough data yet", fmt.Sprintf("This needs %d days of data for at least two times of day. Leave CrayonKat running while you use your PC.", enoughDays)
	}
	byPing := func(a, b *dayPart) int { return cmp.Compare(a.ping(), b.ping()) }
	byShare := func(a, b *dayPart) int { return cmp.Compare(a.share(), b.share()) }
	lowest, highest := slices.MinFunc(known, byPing).ping(), slices.MaxFunc(known, byPing).ping()
	if lowest == noPing {
		return "No answers", "No pings were answered at the times measured, so there's nothing to compare."
	}
	if fewest := slices.MinFunc(known, byShare); highest-lowest <= samePing && slices.MaxFunc(known, byShare).share()-fewest.share() < sameDays {
		if fewest.share() >= 0.5 {
			return "All times are similar", "Your ping is about " + shortTime(lowest) + " at any time of day, but there were problems on at least half of the days."
		}
		return "Any time is good", "Your ping is about " + shortTime(lowest) + ", whenever you play."
	}

	low := slices.DeleteFunc(slices.Clone(known), func(p *dayPart) bool { return p.ping() > lowest+samePing })
	fewest := slices.MinFunc(low, byShare).share()
	var best *dayPart
	for _, p := range low {
		if p.share() < fewest+sameDays {
			best = p
		}
	}
	high := slices.DeleteFunc(slices.Clone(known), func(p *dayPart) bool { return p == best || p.ping() < highest-samePing })
	worst := slices.MaxFunc(high, byShare)
	worst.Worst = true
	return best.Hours, upperFirst(best.about()) + ". The worst time is " + worst.Hours + ": " + worst.about() + "."
}

// noPing is for a time when nothing ever came back. It's slower than any other.
const noPing = time.Hour

func (p dayPart) ping() time.Duration { return cmp.Or(p.usual, noPing) }

// about has both reasons in it. Which one decided differs.
func (p dayPart) about() string {
	if p.usual == 0 {
		return "no answers at all"
	}
	return fmt.Sprintf("usually %s, with problems on %d of %d days", shortTime(p.usual), p.Bad, p.Days)
}

// middle is the median, 0 for an empty list.
func middle(list []time.Duration) time.Duration {
	if len(list) == 0 {
		return 0
	}
	list = slices.Clone(list)
	slices.Sort(list)
	return list[len(list)/2]
}

func hourText(h int) string { return time.Date(2000, 1, 1, h, 0, 0, 0, time.UTC).Format("3 PM") }

// connectionBest answers with the card for the picked server, or for the
// internet if there's none. An open page asks now and then.
func (a *admin) connectionBest(w http.ResponseWriter, r *http.Request) {
	s := a.connection.Status()
	if !s.On || s.Err != nil || a.history == nil {
		http.Error(w, "Not measuring.", http.StatusNotFound)
		return
	}
	id, name := connection.InternetID, "Internet"
	if s.Game.Server.ID != "" {
		id, name = s.Game.Server.ID, s.Game.Server.Name()
	}
	res, err := a.bestTime(r.Context(), id, time.Now())
	if err != nil {
		if r.Context().Err() == nil {
			slog.Error("read the best time to play", "err", err)
		}
		http.Error(w, "The history couldn't be read.", http.StatusInternalServerError)
		return
	}
	res.Name = name
	w.Header().Set("Cache-Control", "no-store")
	render(w, "connection-best", res, http.StatusOK)
}

func (a *admin) bestTime(ctx context.Context, id string, now time.Time) (bestTime, error) {
	// From midnight, or it would touch 31 days.
	since := time.Date(now.Year(), now.Month(), now.Day()-bestDays+1, 0, 0, 0, 0, now.Location())
	parts, err := a.history.NetParts(ctx, id, since, bestStep)
	if err != nil {
		return bestTime{}, err
	}
	return bestTimes(parts, now), nil
}
