package status

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// newTestMonitors makes a list owner over a temporary file, recording every
// list it applies.
func newTestMonitors(t *testing.T, start ...scheduler.Monitor) (*Monitors, string, *[][]scheduler.Monitor) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "monitors.json")
	if err := scheduler.Save(path, start); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var applied [][]scheduler.Monitor
	apply := func(list []scheduler.Monitor, _ scheduler.Rename) error {
		mu.Lock()
		defer mu.Unlock()
		applied = append(applied, list)
		return nil
	}
	return NewMonitors(path, start, apply), path, &applied
}

func mon(name string) scheduler.Monitor {
	return scheduler.Monitor{Name: name, Target: "https://" + name + ".example", Interval: 30 * time.Second}
}

// names lists the monitor names in order.
func names(ms []scheduler.Monitor) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

func TestMonitorsChanges(t *testing.T) {
	renamed := mon("shop2")
	tests := []struct {
		name   string
		change func(m *Monitors) error
		want   []string
	}{
		{"add goes first", func(m *Monitors) error { return m.Add(mon("api")) }, []string{"api", "blog", "shop"}},
		// A rename keeps the monitor's place in the list.
		{"edit in place", func(m *Monitors) error { return m.Edit("blog", renamed) }, []string{"shop2", "shop"}},
		{"delete", func(m *Monitors) error { return m.Delete("blog") }, []string{"shop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, path, applied := newTestMonitors(t, mon("blog"), mon("shop"))
			if err := tt.change(m); err != nil {
				t.Fatal(err)
			}
			if got := names(m.List()); !slices.Equal(got, tt.want) {
				t.Errorf("list = %v, want %v", got, tt.want)
			}
			// The file, the running program and the list all agree.
			saved, err := scheduler.LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := names(saved); !slices.Equal(got, tt.want) {
				t.Errorf("file = %v, want %v", got, tt.want)
			}
			if len(*applied) != 1 || !slices.Equal(names((*applied)[0]), tt.want) {
				t.Errorf("applied = %v, want one list %v", *applied, tt.want)
			}
		})
	}
}

// Only the same site under a new name is a rename.
func TestMonitorsRename(t *testing.T) {
	renamed, slower, moved, both := mon("blog"), mon("blog"), mon("blog"), mon("blog")
	renamed.Name = "news"
	slower.Interval = time.Hour
	moved.Target = "https://new.example"
	both.Name, both.Target = "news", "https://new.example"
	tests := []struct {
		name string
		mon  scheduler.Monitor
		want scheduler.Rename
	}{
		{"new name", renamed, scheduler.Rename{From: "blog", To: "news"}},
		{"new interval", slower, scheduler.Rename{}},
		{"new target", moved, scheduler.Rename{}},
		{"new name and target", both, scheduler.Rename{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _, _ := newTestMonitors(t, mon("shop"), mon("blog"))
			var got scheduler.Rename
			m.apply = func(_ []scheduler.Monitor, r scheduler.Rename) error { got = r; return nil }
			if err := m.Edit("blog", tt.mon); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("rename = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestMonitorsMove(t *testing.T) {
	tests := []struct {
		name, after string
		want        []string
	}{
		{"c", "", []string{"c", "a", "b", "d"}},
		{"a", "c", []string{"b", "c", "a", "d"}},
		{"a", "d", []string{"b", "c", "d", "a"}},
		{"d", "a", []string{"a", "d", "b", "c"}},
		{"b", "a", []string{"a", "b", "c", "d"}}, // already there
	}
	for _, tt := range tests {
		t.Run(tt.name+" after "+tt.after, func(t *testing.T) {
			m, path, _ := newTestMonitors(t, mon("a"), mon("b"), mon("c"), mon("d"))
			if err := m.Move(tt.name, tt.after); err != nil {
				t.Fatal(err)
			}
			saved, err := scheduler.LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(names(saved), tt.want) || !slices.Equal(names(m.List()), tt.want) {
				t.Errorf("file = %v, list = %v, want %v", names(saved), names(m.List()), tt.want)
			}
		})
	}
}

func TestMonitorsRefused(t *testing.T) {
	bad := mon("bad")
	bad.Target = "example.com"
	tests := []struct {
		name      string
		change    func(m *Monitors) error
		wantField string
		notFound  bool
	}{
		{"invalid target", func(m *Monitors) error { return m.Add(bad) }, "target", false},
		{"name taken", func(m *Monitors) error { return m.Add(mon("blog")) }, "name", false},
		{"rename onto another", func(m *Monitors) error { return m.Edit("blog", mon("shop")) }, "name", false},
		{"edit missing", func(m *Monitors) error { return m.Edit("nope", mon("nope")) }, "", true},
		{"delete missing", func(m *Monitors) error { return m.Delete("nope") }, "", true},
		{"move missing", func(m *Monitors) error { return m.Move("nope", "blog") }, "", true},
		// Removed in another tab since this page was opened.
		{"move after missing", func(m *Monitors) error { return m.Move("blog", "nope") }, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, path, applied := newTestMonitors(t, mon("blog"), mon("shop"))
			err := tt.change(m)
			if tt.notFound {
				if !errors.Is(err, ErrNoMonitor) {
					t.Errorf("error = %v, want ErrNoMonitor", err)
				}
			} else {
				var ie *scheduler.InvalidError
				if !errors.As(err, &ie) || ie.Field != tt.wantField {
					t.Errorf("error = %v, want an InvalidError on %q", err, tt.wantField)
				}
			}
			// Refused before saving: nothing changed anywhere.
			saved, _ := scheduler.LoadFile(path)
			if got := names(saved); !slices.Equal(got, []string{"blog", "shop"}) {
				t.Errorf("file = %v, want it untouched", got)
			}
			if len(*applied) != 0 {
				t.Errorf("applied %v, want nothing", *applied)
			}
		})
	}
}

func TestMonitorsSaveFails(t *testing.T) {
	// A folder that doesn't exist: the save fails, so the running monitors
	// must stay as they were and still match the file.
	var applied int
	apply := func([]scheduler.Monitor, scheduler.Rename) error { applied++; return nil }
	m := NewMonitors(filepath.Join(t.TempDir(), "missing", "monitors.json"), []scheduler.Monitor{mon("blog")}, apply)
	if err := m.Add(mon("api")); err == nil {
		t.Fatal("Add() worked, want the save error")
	}
	if got := names(m.List()); !slices.Equal(got, []string{"blog"}) || applied != 0 {
		t.Errorf("list = %v, applied %d times; want [blog] and none", got, applied)
	}
}

func TestMonitorsConcurrentAdds(t *testing.T) {
	// Two saves at the same moment must not both start from the old list
	// and lose one of the changes.
	m, path, _ := newTestMonitors(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if err := m.Add(mon(fmt.Sprint("m", i))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	saved, err := scheduler.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 20 || len(m.List()) != 20 {
		t.Errorf("file has %d monitors, list %d; want 20", len(saved), len(m.List()))
	}
}
