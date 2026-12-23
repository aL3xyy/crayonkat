package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aL3xyy/crayonkat/internal/files"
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
	Expect   probe.Expect // What a website has to answer with.
	Picture  string       // File name of its round picture, or empty. Only the pages use it.
}

// Recent reports whether a check that finished at that time still says how the
// monitor is doing now. It doesn't when two runs in a row are missing, like
// after CrayonKat was off or the laptop slept. A check from the future doesn't
// either: a Pi without a battery clock starts with an old time.
func (m Monitor) Recent(finished, now time.Time) bool {
	return now.Sub(finished).Abs() <= 2*m.Interval+maxTimeout
}

// Rename says that a monitor got a new name but still checks the same target.
// The zero value means there was none.
type Rename struct{ From, To string }

// MaxMonitors caps how many monitors can run at once: 10,000 is the size
// the load test covered.
const MaxMonitors = 10_000

// InvalidError says which field of a monitor is wrong, so the dashboard can
// show the message next to that field. Field is "name", "target", "picture",
// "interval", "expect_status" or "expect_text", or "" when the problem is the list as a whole.
type InvalidError struct {
	Field string
	Err   error
}

func (e *InvalidError) Error() string {
	if e.Field == "" {
		return e.Err.Error()
	}
	return e.Field + ": " + e.Err.Error()
}

func (e *InvalidError) Unwrap() error { return e.Err }

// fileMonitor is one monitor as it's written in the file. JSON has no
// duration type, so the interval is text like "30s".
type fileMonitor struct {
	Name     string `json:"name"`
	Target   string `json:"target"`
	Interval string `json:"interval,omitempty"`
	Status   int    `json:"expect_status,omitempty"`
	Text     string `json:"expect_text,omitempty"`
	Picture  string `json:"picture,omitempty"`
}

// Load reads a JSON list of monitors and checks every field, so a bad file
// fails at startup instead of misbehaving later. An empty list is fine: a
// fresh install adds its monitors in the dashboard.
func Load(r io.Reader) ([]Monitor, error) {
	var raw []fileMonitor
	dec := json.NewDecoder(r)
	// Without this, a typo like "intervall" is silently ignored.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("parse JSON: %w", err)
	}

	monitors := make([]Monitor, 0, len(raw))
	for i, m := range raw {
		interval, err := parseInterval(m.Interval)
		if err != nil {
			return nil, fmt.Errorf("monitor %d %q: %w", i+1, m.Name, &InvalidError{"interval", err})
		}
		monitors = append(monitors, Monitor{Name: m.Name, Target: m.Target, Interval: interval,
			Expect: probe.Expect{Status: m.Status, Text: m.Text}, Picture: m.Picture})
	}
	if err := Validate(monitors); err != nil {
		return nil, err
	}
	return monitors, nil
}

// LoadFile loads the monitors file at path. A missing file is an empty list,
// so the first run works before anything was saved.
func LoadFile(path string) ([]Monitor, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []Monitor{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	monitors, err := Load(f)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	return monitors, nil
}

// Validate checks every monitor and the list as a whole: unique names and at
// most MaxMonitors. Errors wrap an *InvalidError naming the field.
func Validate(monitors []Monitor) error {
	if len(monitors) > MaxMonitors {
		return &InvalidError{"", fmt.Errorf("more than %d monitors", MaxMonitors)}
	}
	// Names show up in every log line, the page and its URLs, so two monitors
	// with the same name would be impossible to tell apart.
	seen := make(map[string]bool, len(monitors))
	for i, m := range monitors {
		err := validateMonitor(m)
		if err == nil && seen[m.Name] {
			err = &InvalidError{"name", errors.New("another monitor already has this name")}
		}
		if err != nil {
			return fmt.Errorf("monitor %d %q: %w", i+1, m.Name, err)
		}
		seen[m.Name] = true
	}
	return nil
}

// validateMonitor checks one monitor on its own.
func validateMonitor(m Monitor) error {
	if strings.TrimSpace(m.Name) == "" {
		return &InvalidError{"name", errors.New("enter a name")}
	}
	// They'd be cleaned out of the dashboard's URLs (/admin/monitors/../edit).
	if m.Name == "." || m.Name == ".." {
		return &InvalidError{"name", errors.New(`can't be "." or ".."`)}
	}
	if m.Target == "" {
		return &InvalidError{"target", errors.New("enter an address")}
	}
	if err := probe.ValidateTarget(m.Target); err != nil {
		return &InvalidError{"target", err}
	}
	if m.Interval < minInterval {
		return &InvalidError{"interval", fmt.Errorf("%s is under the %s minimum", m.Interval, minInterval)}
	}
	if err := validateExpect(m); err != nil {
		return err
	}
	if m.Picture != "" && !ValidPicture(m.Picture) {
		return &InvalidError{"picture", fmt.Errorf("%q isn't a picture saved by the dashboard", m.Picture)}
	}
	return nil
}

// maxExpectText is enough for a sentence. The whole page doesn't belong here.
const maxExpectText = 200

func validateExpect(m Monitor) error {
	want := m.Expect
	web := strings.HasPrefix(m.Target, "http://") || strings.HasPrefix(m.Target, "https://")
	switch s := want.Status; {
	case s == 0:
	case !web:
		return &InvalidError{"expect_status", errors.New("this only works for http:// and https:// addresses")}
	case s >= 300 && s < 400:
		return &InvalidError{"expect_status", errors.New("CrayonKat follows redirects, so enter the code of the final page")}
	case s < 200 || s > 599:
		return &InvalidError{"expect_status", ErrStatusCode}
	}
	switch {
	case want.Text == "":
	case !web:
		return &InvalidError{"expect_text", errors.New("this only works for http:// and https:// addresses")}
	case utf8.RuneCountInString(want.Text) > maxExpectText:
		return &InvalidError{"expect_text", fmt.Errorf("this text is too long. Use at most %d characters", maxExpectText)}
	case strings.ContainsFunc(want.Text, unicode.IsControl):
		return &InvalidError{"expect_text", errors.New("use only one line of text")}
	case strings.TrimSpace(want.Text) != want.Text:
		// Nobody sees a space that was pasted along, only a site that's down.
		return &InvalidError{"expect_text", errors.New("remove the space at the start or end")}
	}
	return nil
}

// ErrStatusCode says which status codes a monitor can expect.
var ErrStatusCode = errors.New("enter a number from 200 to 599")

// pictureName is what the dashboard calls its picture files: rand.Text plus
// the extension.
var pictureName = regexp.MustCompile(`^[A-Z2-7]{26}\.png$`)

// ValidPicture reports whether name can be a monitor's picture file. Being
// this strict keeps paths like ../crayonkat.db out.
func ValidPicture(name string) bool { return pictureName.MatchString(name) }

// Save writes the monitors to path. A crash can't leave half a file.
func Save(path string, monitors []Monitor) error {
	raw := make([]fileMonitor, len(monitors))
	for i, m := range monitors {
		raw[i] = fileMonitor{Name: m.Name, Target: m.Target, Interval: FormatInterval(m.Interval),
			Status: m.Expect.Status, Text: m.Expect.Text, Picture: m.Picture}
	}
	b, err := json.MarshalIndent(raw, "", "  ")
	if err == nil {
		err = files.Replace(path, append(b, '\n'))
	}
	if err != nil {
		return fmt.Errorf("save monitors: %w", err)
	}
	return nil
}

// FormatInterval writes an interval the way a person would type it: "1m"
// rather than Go's "1m0s". The file and the dashboard both use it.
func FormatInterval(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	default:
		return fmt.Sprintf("%ds", d/time.Second)
	}
}

// parseInterval turns text like "30s" into a duration. Empty means the
// default; the minimum is checked by Validate.
func parseInterval(s string) (time.Duration, error) {
	if s == "" {
		return defaultInterval, nil
	}
	return time.ParseDuration(s)
}
