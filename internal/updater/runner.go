package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

const (
	// minPageRatio rejects a release that would drop more than half of the
	// current pages: a broken or hostile mirror must not wipe the content.
	minPageRatio = 0.5
	// maxRetry bounds the wait after a failed check.
	maxRetry = time.Hour
	// watchEvery is how often the data file is checked for changes made by
	// "tldr-server update" in another process.
	watchEvery = time.Minute
	// startDelay keeps the first download away from container start, so a
	// restart loop does not hammer the source.
	startDelay = time.Minute
)

// Status describes the updater for /api/status.
type Status struct {
	Enabled    bool      `json:"enabled"`
	Interval   string    `json:"interval,omitempty"`
	LastCheck  time.Time `json:"last_check,omitzero"`
	LastUpdate time.Time `json:"last_update,omitzero"`
	NextCheck  time.Time `json:"next_check,omitzero"`
	LastError  string    `json:"last_error,omitempty"`
}

// Runner keeps the served pages up to date: it downloads new releases on a
// schedule, verifies and validates them, swaps them in and persists them.
// On any failure the current pages stay in place.
type Runner struct {
	Source   string        // release base URL or local directory
	Interval time.Duration // 0 disables scheduled downloads
	DataFile string        // where updates are persisted; "" disables persisting and watching
	Client   *http.Client
	Log      *slog.Logger
	Current  func() *pages.Store
	Apply    func(*pages.Store)
	// MustPersist makes a failure to save DataFile an error (for the
	// one-off "update" command, which has nothing else to show for it).
	MustPersist bool

	now   func() time.Time // for tests
	delay time.Duration    // overrides startDelay in tests

	mu     sync.Mutex
	status Status
	stamp  fileStamp // DataFile as last loaded or written
}

type fileStamp struct {
	size int64
	mod  time.Time
}

func (r *Runner) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// Status returns a snapshot of the updater state.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	s.Enabled = r.Interval > 0
	if s.Enabled {
		s.Interval = r.Interval.String()
	}
	return s
}

// ErrUnchanged is returned by Update when the source has the pages already
// being served.
var ErrUnchanged = errors.New("pages are up to date")

// Update checks the source once and, if it has a different release, installs
// it. It returns the new store, or ErrUnchanged.
func (r *Runner) Update(ctx context.Context) (*pages.Store, error) {
	st, err := r.update(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status.LastCheck = r.clock().UTC().Truncate(time.Second)
	switch {
	case err == nil:
		r.status.LastUpdate = r.status.LastCheck
		r.status.LastError = ""
	case errors.Is(err, ErrUnchanged):
		r.status.LastError = ""
	default:
		r.status.LastError = err.Error()
	}
	return st, err
}

func (r *Runner) update(ctx context.Context) (*pages.Store, error) {
	cur := r.Current()
	sum, err := LatestSum(ctx, r.Client, r.Source)
	if err != nil {
		return nil, fmt.Errorf("check: %w", err)
	}
	if cur != nil && sum == cur.Info().SHA256 {
		return nil, ErrUnchanged
	}
	rel, err := Fetch(ctx, r.Client, r.Source)
	if err != nil {
		return nil, fmt.Errorf("download: %w", err)
	}
	if cur != nil && rel.SHA256 == cur.Info().SHA256 {
		return nil, ErrUnchanged
	}
	info := pages.Info{
		Version:   rel.Version,
		UpdatedAt: r.clock().UTC().Truncate(time.Second),
		SHA256:    rel.SHA256,
		Source:    rel.Source,
	}
	if info.Version == "" {
		info.Version = "unknown"
	}
	var buf bytes.Buffer
	if err := Repack(rel.Zip, info, &buf); err != nil {
		return nil, fmt.Errorf("repack: %w", err)
	}
	rel.Zip = nil
	st, err := pages.LoadArchive(bytes.NewReader(buf.Bytes()))
	if err != nil {
		return nil, fmt.Errorf("validate: %w", err)
	}
	if cur != nil && float64(st.PageCount()) < minPageRatio*float64(cur.PageCount()) {
		return nil, fmt.Errorf("validate: release has %d pages, current has %d; refusing to drop more than half", st.PageCount(), cur.PageCount())
	}

	// Swap first: a read-only data directory must not prevent updates.
	if r.Apply != nil {
		r.Apply(st)
	}
	if r.DataFile != "" {
		if err := r.persist(buf.Bytes()); err != nil {
			if r.MustPersist {
				return nil, fmt.Errorf("save: %w", err)
			}
			r.Log.Warn("updated pages are served but not saved; they are lost on restart", "path", r.DataFile, "err", err)
		}
	}
	buf = bytes.Buffer{}
	debug.FreeOSMemory()
	return st, nil
}

// persist writes data to DataFile atomically.
func (r *Runner) persist(data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(r.DataFile), ".pages-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), r.DataFile); err != nil {
		return err
	}
	r.mu.Lock()
	r.stamp = statFile(r.DataFile)
	r.mu.Unlock()
	return nil
}

func statFile(p string) fileStamp {
	fi, err := os.Stat(p)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{fi.Size(), fi.ModTime()}
}

// reloadIfChanged loads DataFile when another process replaced it.
func (r *Runner) reloadIfChanged() {
	if r.DataFile == "" {
		return
	}
	now := statFile(r.DataFile)
	r.mu.Lock()
	changed := now != r.stamp
	r.stamp = now
	r.mu.Unlock()
	if !changed || now == (fileStamp{}) {
		return
	}
	f, err := os.Open(r.DataFile)
	if err != nil {
		r.Log.Error("cannot open changed pages", "path", r.DataFile, "err", err)
		return
	}
	defer f.Close()
	st, err := pages.LoadArchive(f)
	if err != nil {
		r.Log.Error("ignoring invalid pages", "path", r.DataFile, "err", err)
		return
	}
	if cur := r.Current(); cur != nil && st.Info().SHA256 != "" && st.Info().SHA256 == cur.Info().SHA256 {
		return
	}
	if r.Apply != nil {
		r.Apply(st)
	}
	debug.FreeOSMemory()
	r.Log.Info("loaded updated pages", "from", r.DataFile, "version", st.Info().Version, "pages", st.PageCount())
}

// firstCheck schedules the first download from the age of the current pages.
func (r *Runner) firstCheck(now time.Time) time.Time {
	d := startDelay
	if r.delay > 0 {
		d = r.delay
	}
	next := now.Add(d + r.jitter(d))
	if cur := r.Current(); cur != nil {
		if due := cur.Info().UpdatedAt.Add(r.Interval); due.After(next) {
			next = due
		}
	}
	return next
}

// jitter spreads checks of many instances: up to a tenth of d, at most an hour.
func (r *Runner) jitter(d time.Duration) time.Duration {
	j := min(d/10, time.Hour)
	if j <= 0 {
		return 0
	}
	return rand.N(j)
}

// Run keeps pages up to date until ctx is done.
func (r *Runner) Run(ctx context.Context) {
	r.mu.Lock()
	if r.DataFile != "" {
		r.stamp = statFile(r.DataFile)
	}
	r.mu.Unlock()

	watch := time.NewTicker(watchEvery)
	defer watch.Stop()

	var timer *time.Timer
	var due <-chan time.Time
	schedule := func(at time.Time) {
		r.mu.Lock()
		r.status.NextCheck = at.UTC().Truncate(time.Second)
		r.mu.Unlock()
		if timer != nil {
			timer.Stop()
		}
		timer = time.NewTimer(at.Sub(r.clock()))
		due = timer.C
	}
	if r.Interval > 0 {
		schedule(r.firstCheck(r.clock()))
		r.Log.Info("pages updater enabled", "interval", r.Interval, "next_check", r.Status().NextCheck)
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-watch.C:
			r.reloadIfChanged()
		case <-due:
			cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			st, err := r.Update(cctx)
			cancel()
			next := r.clock().Add(r.Interval + r.jitter(r.Interval))
			switch {
			case err == nil:
				r.Log.Info("pages updated", "version", st.Info().Version, "pages", st.PageCount())
			case errors.Is(err, ErrUnchanged):
				r.Log.Info("pages are up to date")
			case ctx.Err() != nil:
				return
			default:
				r.Log.Error("pages update failed; serving current pages", "err", err)
				next = r.clock().Add(min(r.Interval, maxRetry))
			}
			schedule(next)
		}
	}
}
