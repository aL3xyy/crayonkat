package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/aL3xyy/crayonkat/internal/files"
)

const (
	repo = "https://github.com/aL3xyy/crayonkat"
	// GitHub sends this to the newest published release, so no API call and
	// no API rate limit. Drafts don't count, so a release isn't seen before
	// release.sh has signed it.
	latest = repo + "/releases/latest/download/"
	// Often enough that an urgent fix reaches people the same day, rare
	// enough to be gentle on GitHub. Push would need a server of our own:
	// copies sit behind routers that nothing outside can connect through.
	every = 6 * time.Hour
	// Check now asks GitHub at most this often. Pressing it 20 times in a
	// row gives the same answer 20 times, from one look.
	again = time.Minute
	// Check now gives up after this. The server stops waiting for an answer
	// after 10 s (WriteTimeout in cmd/crayonkat), and a slow GitHub can take
	// a minute. Without this the menu would say CrayonKat isn't running.
	nowLimit = 8 * time.Second
	// release.json is well under 1 KiB. Anything this big is wrong, and isn't
	// read into memory.
	maxFileSize = 1 << 20
)

// Release is a newer version, for the notice in the dashboard.
type Release struct {
	Version string
	URL     string // its GitHub page, where the downloads are
	File    File   // the download for this computer, empty if there's none
	Notes   []string
}

// Watcher looks for a newer release at the start and then every 6 hours, unless
// it's turned off. Only plain releases should run one: a build between tags
// never looks (see IsRelease).
type Watcher struct {
	current string
	path    string // where the switch is saved
	trusted []string
	get     func(ctx context.Context, name string) ([]byte, error)
	wake    chan struct{}

	// looking lets one look run at a time, so Check now and the look every
	// 6 hours don't both go to GitHub at once. It's held for a whole
	// download, so mu stays free and the pages never wait on the network.
	// A channel and not a mutex: waiting for it can give up when Check now
	// runs out of time.
	looking chan struct{}

	mu    sync.Mutex
	saved settings
	// unread means that the file is there but couldn't be read. Then only the
	// switch replaces it.
	unread bool
	// off counts the times looking was turned off. A look only keeps what it
	// found if it didn't change meanwhile, so one that was already running
	// can't bring back the notice someone just turned off.
	off     int
	found   Release   // empty until a newer one is found
	checked time.Time // when the last look finished, zero before the first
	lastErr error     // why that look failed
}

// Status is what the settings menu shows about updates.
type Status struct {
	On      bool
	Found   Release   // Version is empty when there's nothing newer
	Checked time.Time // when the last look finished, zero before the first
	Err     error     // why that look failed
}

type settings struct {
	Off bool `json:"off,omitzero"`
	// Newest is the newest version that was offered with a good signature.
	Newest string `json:"newest,omitzero"`
}

// IsRelease says if v is a plain release like v1.2.3, the only kind that
// looks for updates.
func IsRelease(v string) bool {
	_, ok := parseVersion(v)
	return ok
}

// NewWatcher returns a watcher for the running version, with the switch
// saved at path. A missing file means on. So does a broken one, with a
// warning: the switch is a small extra and mustn't stop the monitoring.
func NewWatcher(current, path string) *Watcher {
	w := &Watcher{
		current: current,
		path:    path,
		trusted: trustedKeys,
		get:     httpGet(&http.Client{Timeout: 30 * time.Second}, latest),
		wake:    make(chan struct{}, 1),
		looking: make(chan struct{}, 1),
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &w.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.saved, w.unread = settings{}, true
		slog.Warn("update setting unreadable, looking for updates", "file", path, "err", err)
	}
	return w
}

// Run looks until ctx is done. A failed look is only logged: no internet at
// the start is normal, and the checks of the monitors matter more.
func (w *Watcher) Run(ctx context.Context) {
	for {
		if w.On() {
			if err := w.look(ctx, ctx, false); err != nil && ctx.Err() == nil {
				slog.Warn("look for a new version", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		case <-w.wake:
		}
	}
}

// CheckNow looks right away, even when the look every 6 hours is off:
// pressing the button is asking. A look in the last minute is answered
// again instead of asking GitHub twice. It gives up after 8 seconds.
func (w *Watcher) CheckNow(ctx context.Context) error {
	limited, cancel := context.WithTimeout(ctx, nowLimit)
	defer cancel()
	return w.look(ctx, limited, true)
}

// look runs check with ctx and keeps when it finished and how, for the menu.
// A look cut short by outer, a closed page or CrayonKat stopping, isn't a
// failed look and isn't kept. One that ran out of time is. With
// recentWillDo, a look within the last minute counts as this one.
func (w *Watcher) look(outer, ctx context.Context, recentWillDo bool) error {
	select {
	case w.looking <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err() // Another look is stuck. It keeps its own answer.
	}
	defer func() { <-w.looking }()
	w.mu.Lock()
	off := w.off
	recent, err := !w.checked.IsZero() && time.Since(w.checked) < again, w.lastErr
	w.mu.Unlock()
	if recentWillDo && recent {
		return err
	}
	err = w.check(ctx, off)
	if outer.Err() != nil {
		return err
	}
	w.mu.Lock()
	if w.off == off {
		w.checked, w.lastErr = time.Now(), err
	}
	w.mu.Unlock()
	return err
}

// check gets the newest release list once. A list that fails the signature
// check is an error and changes nothing, so a fake one can't hide a real
// notice either. off is the count from when the look started.
func (w *Watcher) check(ctx context.Context, off int) error {
	list, err := w.get(ctx, "release.json")
	if err != nil {
		return err
	}
	sig, err := w.get(ctx, "release.json.sig")
	if err != nil {
		return err
	}
	l, err := check(list, sig, w.trusted, w.current)
	if errors.Is(err, ErrNotNewer) {
		return nil
	}
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.off != off {
		return nil // Turned off while this look ran.
	}
	// An older list can still be signed, like one from a cache. It's newer
	// than what runs, but not than what was found already. The same one again
	// stops here too, so the log says it once.
	if w.found.Version != "" && !newer(l.Version, w.found.Version) {
		return nil
	}
	// The same, but from before a restart. This one is an error: nothing newer is
	// shown in the menu, and "up to date" would be wrong.
	if IsRelease(w.saved.Newest) && newer(w.saved.Newest, l.Version) {
		return fmt.Errorf("offered %s, but %s was out already", l.Version, w.saved.Newest)
	}
	if w.saved.Newest != l.Version && !w.unread {
		next := w.saved
		next.Newest = l.Version
		if err := w.save(next); err != nil {
			slog.Warn("remember the newest version", "err", err) // The update itself is fine.
		}
	}
	// The version passed parseVersion, so it's safe in a URL.
	w.found = Release{Version: l.Version, URL: repo + "/releases/tag/" + l.Version, File: l.Files[system], Notes: l.Notes}
	slog.Info("a new version is out", "version", l.Version, "running", w.current, "download", w.found.URL)
	return nil
}

// Found returns the newer release, if there is one.
func (w *Watcher) Found() (Release, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.found, w.found.Version != ""
}

// Status returns everything the settings menu shows.
func (w *Watcher) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return Status{On: !w.saved.Off, Found: w.found, Checked: w.checked, Err: w.lastErr}
}

// On says if it looks for updates.
func (w *Watcher) On() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.saved.Off
}

// save writes the settings and uses them from then on. w.mu is held.
func (w *Watcher) save(next settings) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := files.Replace(w.path, data); err != nil {
		return err
	}
	w.saved = next
	return nil
}

// SetOn turns looking on or off and saves that. Turning it on looks right
// away instead of up to 6 hours later. Turning it off forgets what was found
// and when it last looked, so the notice stops: that's what someone turning
// it off wants. Check now can still find it again.
func (w *Watcher) SetOn(on bool) error {
	w.mu.Lock()
	next := w.saved
	next.Off = !on
	err := w.save(next)
	if err == nil {
		w.unread = false
		if !on {
			// The last look too, or the menu would say "up to date" about
			// a version it just forgot.
			w.found, w.checked, w.lastErr = Release{}, time.Time{}, nil
			w.off++
		}
	}
	w.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save update setting: %w", err)
	}
	if on {
		select {
		case w.wake <- struct{}{}:
		default: // A look is already coming.
		}
	}
	return nil
}

// httpGet returns a function that downloads base+name. It sends nothing but
// the request itself: no version, no ID.
func httpGet(client *http.Client, base string) func(ctx context.Context, name string) ([]byte, error) {
	return func(ctx context.Context, name string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+name, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("get %s: %s", name, resp.Status)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxFileSize+1))
		if err != nil {
			return nil, fmt.Errorf("get %s: %w", name, err)
		}
		if len(data) > maxFileSize {
			return nil, fmt.Errorf("get %s: bigger than %d bytes", name, maxFileSize)
		}
		return data, nil
	}
}
