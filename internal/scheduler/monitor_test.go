package scheduler

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/probe"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []Monitor
		wantErr bool
	}{
		{
			name: "valid",
			input: `[
				{"name": "blog", "target": "https://example.com", "interval": "1m"},
				{"name": "db port", "target": "tcp://example.com:5432", "interval": "30s"}
			]`,
			want: []Monitor{
				{Name: "blog", Target: "https://example.com", Interval: time.Minute},
				{Name: "db port", Target: "tcp://example.com:5432", Interval: 30 * time.Second},
			},
		},
		{
			name:  "default interval",
			input: `[{"name": "blog", "target": "https://example.com"}]`,
			want:  []Monitor{{Name: "blog", Target: "https://example.com", Interval: time.Minute}},
		},
		{
			name:  "what a page has to answer",
			input: `[{"name": "api", "target": "https://example.com", "expect_status": 401, "expect_text": "log in"}]`,
			want:  []Monitor{{Name: "api", Target: "https://example.com", Interval: time.Minute, Expect: probe.Expect{Status: 401, Text: "log in"}}},
		},
		{name: "too short", input: `[{"name": "a", "target": "https://example.com", "interval": "5s"}]`, wantErr: true},
		{name: "bad interval", input: `[{"name": "a", "target": "https://example.com", "interval": "soon"}]`, wantErr: true},
		{name: "no target", input: `[{"name": "a"}]`, wantErr: true},
		{name: "bad target", input: `[{"name": "a", "target": "example.com"}]`, wantErr: true},
		{name: "same name twice", input: `[{"name": "a", "target": "https://example.com"}, {"name": "a", "target": "dns://example.com"}]`, wantErr: true},
		{name: "no name", input: `[{"target": "https://example.com"}]`, wantErr: true},
		{name: "unknown field", input: `[{"name": "a", "target": "https://example.com", "intervall": "30s"}]`, wantErr: true},
		// A fresh install starts with nothing and adds monitors in the dashboard.
		{name: "empty list", input: `[]`, want: []Monitor{}},
		{name: "not JSON", input: `hello`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(strings.NewReader(tt.input))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load() = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Load() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	ok := Monitor{Name: "blog", Target: "https://example.com", Interval: time.Minute}
	expect := func(target string, status int, text string) []Monitor {
		return []Monitor{{Name: "blog", Target: target, Interval: time.Minute, Expect: probe.Expect{Status: status, Text: text}}}
	}
	with := func(f func(*Monitor)) Monitor { m := ok; f(&m); return m }
	tooMany := make([]Monitor, MaxMonitors+1)
	for i := range tooMany {
		tooMany[i] = Monitor{Name: fmt.Sprint(i), Target: "https://example.com", Interval: time.Minute}
	}
	tests := []struct {
		name      string
		monitors  []Monitor
		wantField string // "" with wantErr means an error about the whole list
		wantErr   bool
	}{
		{"valid", []Monitor{ok}, "", false},
		{"empty", nil, "", false},
		// The dashboard puts each error next to its field, so the field matters.
		{"no name", []Monitor{with(func(m *Monitor) { m.Name = "" })}, "name", true},
		{"same name", []Monitor{ok, ok}, "name", true},
		{"dot name", []Monitor{with(func(m *Monitor) { m.Name = ".." })}, "name", true},
		{"bad target", []Monitor{with(func(m *Monitor) { m.Target = "example.com" })}, "target", true},
		{"short interval", []Monitor{with(func(m *Monitor) { m.Interval = time.Second })}, "interval", true},
		{"picture outside the folder", []Monitor{with(func(m *Monitor) { m.Picture = "../crayonkat.db" })}, "picture", true},
		{"expected status and text", expect("http://example.com", 599, strings.Repeat("ä", 200)), "", false},
		{"expects a redirect", expect("https://example.com", 301, ""), "expect_status", true},
		{"no such status", expect("https://example.com", 99, ""), "expect_status", true},
		{"negative status", expect("https://example.com", -1, ""), "expect_status", true},
		{"status of a port", expect("tcp://example.com:80", 200, ""), "expect_status", true},
		{"text of a domain", expect("dns://example.com", 0, "hi"), "expect_text", true},
		{"long text", expect("https://example.com", 0, strings.Repeat("a", 201)), "expect_text", true},
		{"two lines of text", expect("https://example.com", 0, "a\nb"), "expect_text", true},
		{"space at the end", expect("https://example.com", 0, "Total: "), "expect_text", true},
		{"only spaces", expect("https://example.com", 0, "  "), "expect_text", true},
		// done is sized to the maximum, so going past it could block workers.
		{"too many", tooMany, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.monitors)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, want error %v", err, tt.wantErr)
			}
			if err == nil {
				return
			}
			var ie *InvalidError
			if !errors.As(err, &ie) {
				t.Fatalf("Validate() error = %v, want an *InvalidError", err)
			}
			if ie.Field != tt.wantField {
				t.Errorf("field = %q, want %q", ie.Field, tt.wantField)
			}
		})
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitors.json")
	want := []Monitor{
		{Name: "blog", Target: "https://example.com", Interval: time.Minute},
		{Name: "db", Target: "tcp://example.com:5432", Interval: 30 * time.Second},
		{Name: "cert", Target: "tls://example.com:443", Interval: time.Hour},
		{Name: "odd", Target: "dns://example.com", Interval: 90 * time.Second},
		{Name: "pic", Target: "dns://example.org", Interval: time.Minute, Picture: "ABCDEFGHIJKLMNOPQRSTUVWXYZ.png"},
		{Name: "shop", Target: "https://example.com/shop", Interval: time.Minute, Expect: probe.Expect{Status: 200, Text: `<b>"Add & buy"</b>`}},
	}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("after save and load = %v, want %v", got, want)
	}

	// People still edit the file by hand, so intervals are written the way
	// they'd type them, not as "1m0s".
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"1m"`, `"30s"`, `"1h"`, `"90s"`} {
		if !strings.Contains(string(b), s) {
			t.Errorf("file is missing interval %s:\n%s", s, b)
		}
	}
}

func TestLoadFileMissing(t *testing.T) {
	// First run: no file yet is an empty list, not an error.
	got, err := LoadFile(filepath.Join(t.TempDir(), "monitors.json"))
	if err != nil || len(got) != 0 {
		t.Errorf("LoadFile() = %v, %v; want an empty list", got, err)
	}
}

func TestSaveFailureKeepsOldFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that can't be written to")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "monitors.json")
	old := []Monitor{{Name: "blog", Target: "https://example.com", Interval: time.Minute}}
	if err := Save(path, old); err != nil {
		t.Fatal(err)
	}
	// A folder the program can't write to, like a full or read-only disk.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	if err := Save(path, nil); err == nil {
		t.Fatal("Save() into a read-only folder worked, want an error")
	}
	got, err := LoadFile(path)
	if err != nil || !slices.Equal(got, old) {
		t.Errorf("file after a failed save = %v, %v; want the old list", got, err)
	}
}

func TestSaveKeepsFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix file modes")
	}
	path := filepath.Join(t.TempDir(), "monitors.json")
	if err := os.WriteFile(path, []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// A temp file starts as 0600; the save must not quietly make the file private.
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("mode after save = %o, want 644", got)
	}
}
