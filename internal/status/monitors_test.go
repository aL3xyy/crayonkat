package status

import (
	"context"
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
	apply := func(ctx context.Context, list []scheduler.Monitor) error {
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
		change func(ctx context.Context, m *Monitors) error
		want   []string
	}{
		{"add goes last", func(ctx context.Context, m *Monitors) error { return m.Add(ctx, mon("api")) }, []string{"blog", "shop", "api"}},
		// A rename keeps the monitor's place in the list.
		{"edit in place", func(ctx context.Context, m *Monitors) error { return m.Edit(ctx, "blog", renamed) }, []string{"shop2", "shop"}},
		{"delete", func(ctx context.Context, m *Monitors) error { return m.Delete(ctx, "blog") }, []string{"shop"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, path, applied := newTestMonitors(t, mon("blog"), mon("shop"))
			if err := tt.change(t.Context(), m); err != nil {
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

func TestMonitorsRefused(t *testing.T) {
	bad := mon("bad")
	bad.Target = "example.com"
	tests := []struct {
		name      string
		change    func(ctx context.Context, m *Monitors) error
		wantField string
		notFound  bool
	}{
		{"invalid target", func(ctx context.Context, m *Monitors) error { return m.Add(ctx, bad) }, "target", false},
		{"name taken", func(ctx context.Context, m *Monitors) error { return m.Add(ctx, mon("blog")) }, "name", false},
		{"rename onto another", func(ctx context.Context, m *Monitors) error { return m.Edit(ctx, "blog", mon("shop")) }, "name", false},
		{"edit missing", func(ctx context.Context, m *Monitors) error { return m.Edit(ctx, "nope", mon("nope")) }, "", true},
		{"delete missing", func(ctx context.Context, m *Monitors) error { return m.Delete(ctx, "nope") }, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, path, applied := newTestMonitors(t, mon("blog"), mon("shop"))
			err := tt.change(t.Context(), m)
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
	apply := func(context.Context, []scheduler.Monitor) error { applied++; return nil }
	m := NewMonitors(filepath.Join(t.TempDir(), "missing", "monitors.json"), []scheduler.Monitor{mon("blog")}, apply)
	if err := m.Add(t.Context(), mon("api")); err == nil {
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
			if err := m.Add(t.Context(), mon(fmt.Sprint("m", i))); err != nil {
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
