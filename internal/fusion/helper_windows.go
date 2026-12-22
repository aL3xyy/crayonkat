package fusion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/aL3xyy/crayonkat/internal/elevate"
	"github.com/aL3xyy/crayonkat/internal/netmerge/engine"
	"github.com/aL3xyy/crayonkat/internal/netmerge/logx"
	"github.com/aL3xyy/crayonkat/internal/netmerge/nics"
	"github.com/aL3xyy/crayonkat/internal/netmerge/tun"
	"github.com/aL3xyy/crayonkat/internal/wintun"
)

// RunHelper is the copy of CrayonKat with admin rights. where is the address
// and the token of the one that started it. It returns when that one says so,
// or is gone.
func RunHelper(where string) error {
	parent, err := elevate.Answer(where)
	if err != nil {
		return err
	}
	defer parent.Close()
	out := reporter{parent}
	logx.SetOutput(out)
	var (
		sched *engine.Scheduler
		stop  func()
	)
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	for line := range parent.Orders() {
		var o order
		if json.Unmarshal(line, &o) != nil {
			continue
		}
		if o.Note {
			if stop != nil {
				sched.SetSpeeds(engineSpeeds(o.Speeds))
			}
			continue
		}
		if stop != nil && !o.On {
			stop()
			stop = nil
		}
		if o.Quit {
			return nil
		}
		if o.On && stop == nil {
			if sched, stop, err = startFusing(out); err != nil {
				out.send(report{Err: err.Error()})
				return err
			}
		}
		if stop != nil {
			sched.SetSpeeds(engineSpeeds(o.Speeds))
		}
	}
	return nil
}

// startFusing takes over the traffic of this machine. stop gives it back.
func startFusing(out reporter) (sched *engine.Scheduler, stop func(), err error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, nil, errors.New("the helper has no admin rights")
	}
	folder, err := wintun.Load()
	if err != nil {
		return nil, nil, fmt.Errorf("set up the network driver: %w", err)
	}
	tun.NoteFolder(folder)
	found, err := nics.DiscoverNics(nil, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("list the connections: %w", err)
	}
	if len(found) == 0 {
		return nil, nil, errors.New("no connection to the internet")
	}
	sched = engine.NewScheduler(found)
	sched.SetAuto(true)
	// For games CrayonKat doesn't know: they stay on one connection, and
	// downloads keep off it.
	sched.SetGameMode(true)
	t := tun.New(engine.NewBalancer(sched))
	if err := t.On(); err != nil {
		t.Close()
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { sched.RunProbes(ctx.Done()) })
	wg.Go(func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		last := time.Now()
		for n := 0; ; n++ {
			out.send(report{On: true, Links: toLinks(sched.Snapshot(), found)})
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				sched.Tick(now.Sub(last))
				last = now
			}
			if n%3 != 2 {
				continue
			}
			// A phone plugged in later, or one that's gone.
			if again, err := nics.DiscoverNics(nil, nil); err == nil {
				found = again
				sched.Update(found)
			}
		}
	})
	return sched, func() {
		cancel()
		wg.Wait()
		t.Close()
	}, nil
}

func toLinks(stats []engine.SlotStats, found []nics.Nic) []Link {
	links := make([]Link, 0, len(stats))
	for _, s := range stats {
		if !s.Present {
			continue
		}
		l := Link{Name: s.Name, Kind: string(nics.Unknown)}
		for _, n := range found {
			if n.Name == s.Name {
				l = toLink(n)
			}
		}
		l.Works = s.State != "no internet" || s.State6 == "up"
		l.Down, l.Up, l.Flows = mbps(s.LinkIn), mbps(s.LinkOut), s.Active
		links = append(links, l)
	}
	return links
}

// reporter writes to CrayonKat. What the engine logs goes there too: a log
// file in a normal folder, written with admin rights, could be a link to any
// other file.
type reporter struct{ *elevate.Parent }

func (r reporter) send(rep report) { _ = r.Send(rep) } // If it's gone, the orders end too.

func (r reporter) Write(p []byte) (int, error) {
	if s := strings.TrimSpace(string(p)); s != "" {
		r.send(report{Log: s})
	}
	return len(p), nil
}
