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
	chartW    = 590
	chartH    = 80
	chartStep = chartW / (historySize - 1)
)

// chart is the response-time chart of an open row, as SVG point lists.
type chart struct {
	State string // the current status, which colours the line
	Max   string // the label at the top of the y axis
	Runs  []run  // one line per stretch of answered checks
	Gaps  []gap  // one shaded band per stretch of DOWN checks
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

// buildChart plots the latency of every answered check (UP or DEGRADED).
// Slots line up with the history bar: padded on the left, newest at the
// right. DOWN checks break the line and are shaded; UNKNOWN checks only
// break it, since they say nothing about the site. ok is false when no check
// answered, so there's nothing to plot.
func buildChart(checks []Check) (chart, bool) {
	var slowest time.Duration
	for _, c := range checks {
		if answered(c) {
			slowest = max(slowest, c.Latency)
		}
	}
	if slowest == 0 {
		return chart{}, false
	}
	// 25% headroom, so the slowest point doesn't touch the top edge.
	top := slowest + slowest/4

	ch := chart{State: stateOf[checks[len(checks)-1].Status], Max: fmtLatency(top)}
	pad := historySize - len(checks)
	x := func(i int) float64 { return float64((pad + i) * chartStep) }
	y := func(i int) float64 { return chartH - float64(checks[i].Latency)/float64(top)*chartH }

	for _, s := range stretches(checks, answered) {
		var points []string
		for i := s.from; i <= s.to; i++ {
			points = append(points, fmt.Sprintf("%.1f,%.1f", x(i), y(i)))
		}
		if s.from == s.to {
			// One point draws nothing, so stretch it over its slot.
			points = []string{fmt.Sprintf("%.1f,%.1f", lo(x(s.from)), y(s.from)), fmt.Sprintf("%.1f,%.1f", hi(x(s.from)), y(s.from))}
		}
		ch.Runs = append(ch.Runs, newRun(points))
	}
	for _, s := range stretches(checks, isDown) {
		from, to := lo(x(s.from)), hi(x(s.to))
		ch.Gaps = append(ch.Gaps, gap{X: fmt.Sprintf("%.1f", from), W: fmt.Sprintf("%.1f", to-from)})
	}
	return ch, true
}

// stretch is a run of neighbouring checks, from and to included.
type stretch struct{ from, to int }

// stretches finds every run of neighbouring checks that match.
func stretches(checks []Check, match func(Check) bool) []stretch {
	var out []stretch
	for i, c := range checks {
		switch {
		case !match(c):
		case i > 0 && match(checks[i-1]):
			out[len(out)-1].to = i
		default:
			out = append(out, stretch{i, i})
		}
	}
	return out
}

func isDown(c Check) bool { return c.Status == probe.StatusDown }

// answered reports whether the site answered, so the latency is its real
// response time and not how long it took to give up.
func answered(c Check) bool {
	return c.Status == probe.StatusUp || c.Status == probe.StatusDegraded
}

// lo and hi are half a slot either side of x, kept inside the chart.
func lo(x float64) float64 { return max(x-chartStep/2, 0) }
func hi(x float64) float64 { return min(x+chartStep/2, chartW) }

// newRun closes the line into an area by dropping down to the bottom edge
// at both ends.
func newRun(points []string) run {
	first, _, _ := strings.Cut(points[0], ",")
	last, _, _ := strings.Cut(points[len(points)-1], ",")
	area := fmt.Sprintf("%s,%d %s %s,%d", first, chartH, strings.Join(points, " "), last, chartH)
	return run{Line: strings.Join(points, " "), Area: area}
}
