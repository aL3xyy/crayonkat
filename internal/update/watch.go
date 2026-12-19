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
	// release.json is well under 1 KiB. Anything this big is wrong, and isn't
	// read into memory.
	maxFileSize = 1 << 20
)

// Release is a newer version, for the notice in the dashboard.
type Release struct {
	Version string
	URL     string // its GitHub page, where the downloads are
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

	mu    sync.Mutex
	saved settings
	found Release // empty until a newer one is found
}

type settings struct {
	Off bool `json:"off,omitzero"`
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
	}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &w.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.saved = settings{}
		slog.Warn("update setting unreadable, looking for updates", "file", path, "err", err)
	}
	return w
}

// Run looks until ctx is done. A failed look is only logged: no internet at
// the start is normal, and the checks of the monitors matter more.
func (w *Watcher) Run(ctx context.Context) {
	for {
		if w.On() {
			if err := w.check(ctx); err != nil && ctx.Err() == nil {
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

// check gets the newest release list once. A list that fails the signature
// check is an error and changes nothing, so a fake one can't hide a real
// notice either.
func (w *Watcher) check(ctx context.Context) error {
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
	// An older list can still be signed, like one from a cache. It's newer
	// than what runs, but not than what was found already. The same one again
	// stops here too, so the log says it once.
	if w.found.Version != "" && !newer(l.Version, w.found.Version) {
		return nil
	}
	// The version passed parseVersion, so it's safe in a URL.
	w.found = Release{Version: l.Version, URL: repo + "/releases/tag/" + l.Version}
	slog.Info("a new version is out", "version", l.Version, "running", w.current, "download", w.found.URL)
	return nil
}

// Found returns the newer release, if there is one and looking is on.
func (w *Watcher) Found() (Release, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.saved.Off || w.found.Version == "" {
		return Release{}, false
	}
	return w.found, true
}

// On says if it looks for updates.
func (w *Watcher) On() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.saved.Off
}

// SetOn turns looking on or off and saves that. Turning it on looks right
// away instead of up to 6 hours later.
func (w *Watcher) SetOn(on bool) error {
	w.mu.Lock()
	next := settings{Off: !on}
	data, err := json.Marshal(next)
	if err == nil {
		err = files.Replace(w.path, data)
	}
	if err == nil {
		w.saved = next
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
