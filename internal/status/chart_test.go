package status

import (
	"reflect"
	"testing"
)

func TestBuildChart(t *testing.T) {
	// Slots are 10 px apart (590 px / 59 gaps), the newest check sits at the
	// right edge like the bars, and the top is the slowest answer + 25%, so
	// 100 ms is 16 px from the top of the 80 px chart.
	tests := []struct {
		name   string
		checks []Check
		want   chart
		wantOK bool
	}{
		{"no checks", nil, chart{}, false},
		// Nothing answered, so there's no line to draw.
		{"only down", []Check{lat(down, 15000)}, chart{}, false},
		{"two answers, padded left", []Check{lat(up, 100), lat(up, 50)},
			chart{
				State: "up", Max: "125 ms",
				Runs: []run{{Line: "580.0,16.0 590.0,48.0", Area: "580.0,80 580.0,16.0 590.0,48.0 590.0,80"}},
			}, true},
		// A single answer would be an invisible one-point line, so it's
		// drawn as a short flat stroke around its slot, kept inside the chart.
		{"one answer", []Check{lat(up, 100)},
			chart{
				State: "up", Max: "125 ms",
				Runs: []run{{Line: "585.0,16.0 590.0,16.0", Area: "585.0,80 585.0,16.0 590.0,16.0 590.0,80"}},
			}, true},
		// The DOWN run breaks the line and gets a shaded band over its
		// slots, half a slot either side.
		{"outage in the middle", []Check{lat(up, 100), lat(down, 15000), lat(down, 15000), lat(up, 100)},
			chart{
				State: "up", Max: "125 ms",
				Runs: []run{
					{Line: "555.0,16.0 565.0,16.0", Area: "555.0,80 555.0,16.0 565.0,16.0 565.0,80"},
					{Line: "585.0,16.0 590.0,16.0", Area: "585.0,80 585.0,16.0 590.0,16.0 590.0,80"},
				},
				Gaps: []gap{{X: "565.0", W: "20.0"}},
			}, true},
		// UNKNOWN breaks the line (there's no latency to plot) but isn't
		// shaded: it says nothing about the site.
		{"unknown breaks the line only", []Check{lat(up, 100), lat(unknown, 0), lat(up, 100)},
			chart{
				State: "up", Max: "125 ms",
				Runs: []run{
					{Line: "565.0,16.0 575.0,16.0", Area: "565.0,80 565.0,16.0 575.0,16.0 575.0,80"},
					{Line: "585.0,16.0 590.0,16.0", Area: "585.0,80 585.0,16.0 590.0,16.0 590.0,80"},
				},
			}, true},
		// The line takes the colour of the current status.
		{"still down", []Check{lat(up, 100), lat(down, 15000)},
			chart{
				State: "down", Max: "125 ms",
				Runs: []run{{Line: "575.0,16.0 585.0,16.0", Area: "575.0,80 575.0,16.0 585.0,16.0 585.0,80"}},
				Gaps: []gap{{X: "585.0", W: "5.0"}},
			}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := buildChart(tt.checks)
			if ok != tt.wantOK || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildChart() = %+v, %v\nwant %+v, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
