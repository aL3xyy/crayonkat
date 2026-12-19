package status

import (
	"errors"
	"slices"
	"sync"

	"github.com/aL3xyy/crayonkat/internal/scheduler"
)

// ErrNoMonitor means the monitor to edit or delete doesn't exist, for
// example because it was deleted in another tab.
var ErrNoMonitor = errors.New("no monitor with that name")

// Monitors owns the monitor list while the program runs. Every change goes
// through it, under one lock: validate, save to the file, then apply to the
// running program. Two saves at the same moment can't both start from the
// old list and lose one change, and a change that fails to validate or save
// changes nothing, so the running monitors always match the file.
type Monitors struct {
	mu    sync.Mutex
	path  string
	list  []scheduler.Monitor
	apply func([]scheduler.Monitor, scheduler.Rename) error
}

// NewMonitors starts with list, as loaded from path. apply hands each saved
// list to the scheduler, the history and the page, and says if a monitor was
// renamed. It should only fail when the program is stopping. It gets no
// request context on purpose: the file is already saved by then, and a
// browser giving up mustn't leave the running program out of step with it.
func NewMonitors(path string, list []scheduler.Monitor, apply func([]scheduler.Monitor, scheduler.Rename) error) *Monitors {
	return &Monitors{path: path, list: slices.Clone(list), apply: apply}
}

// List returns a copy of the current monitors, in file order.
func (m *Monitors) List() []scheduler.Monitor {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.list)
}

// Get returns the monitor with that name.
func (m *Monitors) Get(name string) (scheduler.Monitor, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := indexOf(m.list, name)
	if i < 0 {
		return scheduler.Monitor{}, false
	}
	return m.list[i], true
}

// Add puts a new monitor at the top of the list.
func (m *Monitors) Add(mon scheduler.Monitor) error {
	return m.change(func(list []scheduler.Monitor) ([]scheduler.Monitor, scheduler.Rename, error) {
		return slices.Insert(list, 0, mon), scheduler.Rename{}, nil
	})
}

// Edit replaces the monitor called name, keeping its place in the list. The
// new version may have a different name.
func (m *Monitors) Edit(name string, mon scheduler.Monitor) error {
	return m.change(func(list []scheduler.Monitor) ([]scheduler.Monitor, scheduler.Rename, error) {
		i := indexOf(list, name)
		if i < 0 {
			return nil, scheduler.Rename{}, ErrNoMonitor
		}
		// With a new target it's another site, so that's not a rename.
		var renamed scheduler.Rename
		if mon.Name != name && mon.Target == list[i].Target {
			renamed = scheduler.Rename{From: name, To: mon.Name}
		}
		list[i] = mon
		return list, renamed, nil
	})
}

// Move puts the monitor called name right after another one, or at the top
// when after is empty. A neighbour instead of a position, because positions
// shift when another tab adds or removes a monitor.
func (m *Monitors) Move(name, after string) error {
	return m.change(func(list []scheduler.Monitor) ([]scheduler.Monitor, scheduler.Rename, error) {
		from := indexOf(list, name)
		if from < 0 {
			return nil, scheduler.Rename{}, ErrNoMonitor
		}
		mon := list[from]
		list = slices.Delete(list, from, from+1)
		to := 0
		if after != "" {
			i := indexOf(list, after)
			if i < 0 {
				return nil, scheduler.Rename{}, ErrNoMonitor
			}
			to = i + 1
		}
		return slices.Insert(list, to, mon), scheduler.Rename{}, nil
	})
}

// Delete removes the monitor called name.
func (m *Monitors) Delete(name string) error {
	return m.change(func(list []scheduler.Monitor) ([]scheduler.Monitor, scheduler.Rename, error) {
		i := indexOf(list, name)
		if i < 0 {
			return nil, scheduler.Rename{}, ErrNoMonitor
		}
		return slices.Delete(list, i, i+1), scheduler.Rename{}, nil
	})
}

// change runs edit on a copy of the list, then validates, saves and applies
// the result, all under the lock. The list is only replaced once all three
// worked.
func (m *Monitors) change(edit func([]scheduler.Monitor) ([]scheduler.Monitor, scheduler.Rename, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next, renamed, err := edit(slices.Clone(m.list))
	if err != nil {
		return err
	}
	if err := scheduler.Validate(next); err != nil {
		return err
	}
	if err := scheduler.Save(m.path, next); err != nil {
		return err
	}
	if err := m.apply(next, renamed); err != nil {
		return err
	}
	m.list = next
	return nil
}

// indexOf finds a monitor by name, or -1.
func indexOf(list []scheduler.Monitor, name string) int {
	return slices.IndexFunc(list, func(mon scheduler.Monitor) bool { return mon.Name == name })
}
