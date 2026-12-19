package status

import (
	"fmt"
	"strings"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

// The chart is drawn in its own coordinate space and stretched to fit by
// the SVG. 590 wide makes the 60 slots exactly 10 apart.
const (
	chartW = 590
	chartH = 80
)

// chart is the response-time chart, as SVG point lists.
type chart struct {
	Max  string // the label at the top of the y axis
	Runs []run  // one line per stretch of answered checks
	Gaps []gap  // one shaded band per stretch of DOWN checks
}

// run is one unbroken stretch of the line, and the soft area under it.
type run struct {
	Line string // polyline points
	Area string // polygon points: the line, closed along the bottom
}

// gap is a band over checks that got no answer.
type gap struct {
	X, W string
}

// slot is one place along the chart, for one check or a group of them. The
// zero value is a place without data.
type slot struct {
	answered bool // latency is a real response time
	down     bool
	latency  time.Duration
}

// buildChart plots the last checks. Slots line up with the history bar:
// padded on the left, newest at the right. UNKNOWN checks say nothing about
// the site, so they're left empty.
func buildChart(checks []Check) (chart, bool) {
	slots := make([]slot, HistorySize)
	pad := HistorySize - len(checks)
	for i, c := range checks {
		slots[pad+i] = slot{answered: answered(c), down: c.Status == probe.StatusDown, latency: c.Latency}
	}
	return drawChart(slots)
}

// drawChart draws a line through the slots with an answer, broken where
// there's none, and shades the ones with a failure. A slot can be both. ok is
// false when nothing answered, so there's no line to draw. It needs at least
// two slots.
func drawChart(slots []slot) (c chart, ok bool) {
	var slowest time.Duration
	for _, s := range slots {
		if s.answered {
			slowest = max(slowest, s.latency)
		}
	}
	if slowest == 0 {
		return chart{}, false
	}
	// 25% headroom, so the slowest point doesn't touch the top edge.
	top := slowest + slowest/4

	c.Max = fmtLatency(top)
	step := float64(chartW) / float64(len(slots)-1)
	x := func(i int) float64 { return float64(i) * step }
	y := func(i int) float64 { return chartH - float64(slots[i].latency)/float64(top)*chartH }
	// Half a slot either side, kept inside the chart.
	left := func(i int) float64 { return max(x(i)-step/2, 0) }
	right := func(i int) float64 { return min(x(i)+step/2, chartW) }

	for _, s := range stretches(slots, func(s slot) bool { return s.answered }) {
		var points []string
		for i := s.from; i <= s.to; i++ {
			points = append(points, fmt.Sprintf("%.1f,%.1f", x(i), y(i)))
		}
		if s.from == s.to {
			// One point draws nothing, so stretch it over its slot.
			points = []string{fmt.Sprintf("%.1f,%.1f", left(s.from), y(s.from)), fmt.Sprintf("%.1f,%.1f", right(s.from), y(s.from))}
		}
		c.Runs = append(c.Runs, newRun(points))
	}
	for _, s := range stretches(slots, func(s slot) bool { return s.down }) {
		from, to := left(s.from), right(s.to)
		c.Gaps = append(c.Gaps, gap{X: fmt.Sprintf("%.1f", from), W: fmt.Sprintf("%.1f", to-from)})
	}
	return c, true
}

// stretch is a run of neighbouring slots, from and to included.
type stretch struct{ from, to int }

// stretches finds every run of neighbouring slots that match.
func stretches(slots []slot, match func(slot) bool) []stretch {
	var out []stretch
	for i, s := range slots {
		switch {
		case !match(s):
		case i > 0 && match(slots[i-1]):
			out[len(out)-1].to = i
		default:
			out = append(out, stretch{i, i})
		}
	}
	return out
}

// answered reports whether the site answered, so the latency is its real
// response time and not how long it took to give up.
func answered(c Check) bool {
	return c.Status == probe.StatusUp || c.Status == probe.StatusDegraded
}

// newRun closes the line into an area by dropping down to the bottom edge
// at both ends.
func newRun(points []string) run {
	first, _, _ := strings.Cut(points[0], ",")
	last, _, _ := strings.Cut(points[len(points)-1], ",")
	area := fmt.Sprintf("%s,%d %s %s,%d", first, chartH, strings.Join(points, " "), last, chartH)
	return run{Line: strings.Join(points, " "), Area: area}
}
