package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

var (
	// ErrWrongFile means that the download isn't the file from the signed list.
	ErrWrongFile = errors.New("the download isn't the file that was released")
	// ErrWentBack means that the new version was installed but didn't start.
	ErrWentBack = errors.New("the new version didn't start")
)

// InstallState is how far an install is.
type InstallState string

const (
	Idle        InstallState = ""
	Downloading InstallState = "downloading"
	Restarting  InstallState = "restarting"
	Failed      InstallState = "failed"
)

// Progress is what the dashboard shows while it installs.
type Progress struct {
	State   InstallState
	Version string
	Percent int   // of the download
	Err     error // why it failed
}

// Installer downloads the release a Watcher found and gets it ready. The swap
// itself is Staged.Run, once CrayonKat has stopped: the history has to be
// closed before anything is changed.
type Installer struct {
	ctx    context.Context
	found  func() (Release, bool)
	stop   context.CancelCauseFunc // ends ctx
	exe    string
	base   string // where the downloads are, up to the version
	client *http.Client

	mu     sync.Mutex
	now    Progress
	staged *Staged
}

// errRestart is why the program stops when it was the Installer that stopped it.
var errRestart = errors.New("restarting as the new version")

// NewInstaller returns an installer for the running program. stop ends ctx,
// and the program has to stop the normal way when ctx ends. The Installer calls
// it when the new version is ready.
func NewInstaller(ctx context.Context, w *Watcher, started Started, stop context.CancelCauseFunc) (*Installer, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	in := &Installer{
		ctx:   ctx,
		found: w.Found,
		stop:  stop,
		exe:   exe,
		base:  repo + "/releases/download/",
		// Slow connections exist, but one that hangs shouldn't hang forever.
		client: &http.Client{Timeout: 15 * time.Minute},
	}
	_ = os.Remove(newPath(exe)) // From a download that was cut short.
	if started.Failed != "" {
		slog.Error("the new version didn't start, so the old one is back", "version", started.Failed, "why", started.Why)
		in.now = Progress{State: Failed, Version: started.Failed, Err: ErrWentBack}
	}
	return in, nil
}

// Start begins to install the release that was found and returns right away.
// Pressing the button twice is the same as once.
func (in *Installer) Start() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.now.State == Downloading || in.now.State == Restarting {
		return nil
	}
	r, ok := in.found()
	if !ok || r.File.Name == "" {
		return errors.New("no new version to install")
	}
	in.now = Progress{State: Downloading, Version: r.Version}
	go in.run(r)
	return nil
}

func (in *Installer) run(r Release) {
	slog.Info("downloading the new version", "version", r.Version)
	if err := in.download(r); err != nil {
		_ = os.Remove(newPath(in.exe))
		if in.ctx.Err() == nil {
			slog.Error("install the new version", "version", r.Version, "err", err)
		}
		in.mu.Lock()
		in.now = Progress{State: Failed, Version: r.Version, Err: err}
		in.mu.Unlock()
		return
	}
	in.mu.Lock()
	in.now = Progress{State: Restarting, Version: r.Version, Percent: 100}
	in.staged = &Staged{Version: r.Version, exe: in.exe, wait: startLimit}
	in.mu.Unlock()
	slog.Info("restarting as the new version", "version", r.Version)
	in.stop(errRestart)
}

// download saves the new program next to the running one and checks it. Next
// to it, because a rename only works on the same disk.
func (in *Installer) download(r Release) error {
	req, err := http.NewRequestWithContext(in.ctx, http.MethodGet,
		in.base+url.PathEscape(r.Version)+"/"+url.PathEscape(r.File.Name), nil)
	if err != nil {
		return err
	}
	resp, err := in.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("get %s: %s", r.File.Name, resp.Status)
	}
	f, err := os.OpenFile(newPath(in.exe), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer f.Close() // For the errors below.
	hash := sha256.New()
	// One byte more than expected is enough to know that it's the wrong file.
	body := io.LimitReader(resp.Body, r.File.Size+1)
	n, err := io.Copy(io.MultiWriter(f, hash, &counter{in: in, size: r.File.Size}), body)
	if err != nil {
		return fmt.Errorf("download %s: %w", r.File.Name, err)
	}
	if n != r.File.Size {
		return fmt.Errorf("%w: got %d bytes or more, want %d", ErrWrongFile, n, r.File.Size)
	}
	if sum := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(sum, r.File.SHA256) {
		return fmt.Errorf("%w: SHA-256 is %s, want %s", ErrWrongFile, sum, r.File.SHA256)
	}
	// On the disk for real before the old program makes room for it.
	if err := f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

// counter keeps the percentage for the dashboard.
type counter struct {
	in         *Installer
	done, size int64
}

func (c *counter) Write(p []byte) (int, error) {
	c.done += int64(len(p))
	c.in.mu.Lock()
	c.in.now.Percent = int(min(c.done*100/max(c.size, 1), 100))
	c.in.mu.Unlock()
	return len(p), nil
}

// Progress says how far it is.
func (in *Installer) Progress() Progress {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.now
}

// Staged returns the new version if the program stopped to switch to it, else
// nil. Only the first reason to stop counts. So someone who closes the window
// just when the download is done gets it closed, and not opened again.
func (in *Installer) Staged() *Staged {
	in.mu.Lock()
	defer in.mu.Unlock()
	if context.Cause(in.ctx) != errRestart {
		return nil
	}
	return in.staged
}

// system is how the release list names the files for this computer.
const system = runtime.GOOS + "/" + runtime.GOARCH
