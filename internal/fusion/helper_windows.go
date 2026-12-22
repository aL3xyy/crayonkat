package fusion

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/aL3xyy/crayonkat/internal/netmerge/engine"
	"github.com/aL3xyy/crayonkat/internal/netmerge/logx"
	"github.com/aL3xyy/crayonkat/internal/netmerge/nics"
	"github.com/aL3xyy/crayonkat/internal/netmerge/tun"
)

// driver is WireGuard's network adapter for programs, version 0.14.1 from
// wintun.net, as it came. Windows checks its signature.
//
//go:embed wintun/wintun.dll
var driver []byte

// driverSum is the one of the file above, so a changed one doesn't get in.
const driverSum = "e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce"

// RunHelper is the copy of CrayonKat with admin rights. where is the address
// and the token of the one that started it. It returns when that one says so,
// or is gone.
func RunHelper(where string) error {
	addr, token, ok := strings.Cut(where, "/")
	to, err := netip.ParseAddrPort(addr)
	if !ok || err != nil || !to.Addr().IsLoopback() {
		return errors.New("this is only for CrayonKat itself")
	}
	conn, err := net.Dial("tcp4", to.String())
	if err != nil {
		return err
	}
	defer conn.Close()
	out := &reporter{conn: conn}
	out.send(report{Token: token})
	logx.SetOutput(out)

	orders := make(chan order)
	go func() {
		defer close(orders)
		lines := bufio.NewScanner(conn)
		for lines.Scan() {
			var o order
			if json.Unmarshal(lines.Bytes(), &o) == nil {
				orders <- o
			}
		}
	}()
	var (
		sched *engine.Scheduler
		stop  func()
	)
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	for o := range orders {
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
func startFusing(out *reporter) (sched *engine.Scheduler, stop func(), err error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, nil, errors.New("the helper has no admin rights")
	}
	if err := loadDriver(); err != nil {
		return nil, nil, fmt.Errorf("set up the network driver: %w", err)
	}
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

// loadDriver writes the driver where only admins can change it, and loads it
// from there. Next to CrayonKat.exe, any program could swap it for its own and
// would get admin rights with the next start.
func loadDriver() error {
	if sum := fmt.Sprintf("%x", sha256.Sum256(driver)); sum != driverSum {
		return errors.New("the driver in this program was changed")
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}
	folder := filepath.Join(programs, "CrayonKat Net Fusion")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	path := filepath.Join(folder, "wintun.dll")
	if have, err := os.ReadFile(path); err != nil || !bytes.Equal(have, driver) {
		if err := os.WriteFile(path, driver, 0o644); err != nil {
			return err
		}
	}
	tun.NoteFolder(folder)
	// The library asks for "wintun.dll" later and gets the one that's loaded.
	_, err = windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	return err
}

// reporter writes to CrayonKat. What the engine logs goes there too: a log
// file in a normal folder, written with admin rights, could be a link to any
// other file.
type reporter struct {
	mu   sync.Mutex
	conn net.Conn
}

func (r *reporter) send(rep report) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = json.NewEncoder(r.conn).Encode(rep) // If it's gone, reading ends too.
}

func (r *reporter) Write(p []byte) (int, error) {
	if s := strings.TrimSpace(string(p)); s != "" {
		r.send(report{Log: s})
	}
	return len(p), nil
}
