package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

const (
	defaultInterval = time.Minute
	// Checking more often hammers the site and can get the probe blocked,
	// which shows up as a false DOWN. It also keeps nextRun away from 0.
	minInterval = 10 * time.Second
)

// Monitor is one target to check on a timer.
type Monitor struct {
	Name     string
	Target   string // Anything probe check takes, like https://… or tcp://host:port.
	Interval time.Duration
}

// Load reads a JSON list of monitors and checks every field, so a bad file
// fails at startup instead of misbehaving later.
func Load(r io.Reader) ([]Monitor, error) {
	// JSON has no duration type, so the interval comes in as text like "30s".
	var raw []struct {
		Name     string `json:"name"`
		Target   string `json:"target"`
		Interval string `json:"interval"`
	}
	dec := json.NewDecoder(r)
	// Without this, a typo like "intervall" is silently ignored.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("parse JSON: %w", err)
	}
	if len(raw) == 0 {
		return nil, errors.New("no monitors in the file")
	}

	monitors := make([]Monitor, 0, len(raw))
	// Names show up in every log line (and later in stored results), so two
	// monitors with the same name would be impossible to tell apart.
	seen := make(map[string]bool, len(raw))
	for i, m := range raw {
		if m.Name == "" {
			return nil, fmt.Errorf("monitor %d: no name", i+1)
		}
		if seen[m.Name] {
			return nil, fmt.Errorf("monitor %d %q: name already used", i+1, m.Name)
		}
		seen[m.Name] = true
		if m.Target == "" {
			return nil, fmt.Errorf("monitor %d %q: no target", i+1, m.Name)
		}
		if err := probe.ValidateTarget(m.Target); err != nil {
			return nil, fmt.Errorf("monitor %d %q: target %q: %w", i+1, m.Name, m.Target, err)
		}
		interval, err := parseInterval(m.Interval)
		if err != nil {
			return nil, fmt.Errorf("monitor %d %q: %w", i+1, m.Name, err)
		}
		monitors = append(monitors, Monitor{Name: m.Name, Target: m.Target, Interval: interval})
	}
	return monitors, nil
}

// parseInterval turns text like "30s" into a duration. Empty means the default.
func parseInterval(s string) (time.Duration, error) {
	if s == "" {
		return defaultInterval, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < minInterval {
		return 0, fmt.Errorf("interval %s is under the %s minimum", d, minInterval)
	}
	return d, nil
}
