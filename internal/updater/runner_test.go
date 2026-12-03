package updater

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// writeRelease puts a release with files into dir.
func writeRelease(t *testing.T, dir string, files map[string]string) []byte {
	t.Helper()
	z := makeZip(t, files)
	if err := os.WriteFile(filepath.Join(dir, ArchiveAsset), z, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, SumsAsset), []byte(sumLine(z, ArchiveAsset)), 0o644); err != nil {
		t.Fatal(err)
	}
	return z
}

type harness struct {
	r       *Runner
	cur     atomic.Pointer[pages.Store]
	applied atomic.Int32
}

func newHarness(t *testing.T, source string) *harness {
	t.Helper()
	h := &harness{}
	h.r = &Runner{
		Source:   source,
		Interval: 24 * time.Hour,
		DataFile: filepath.Join(t.TempDir(), "pages.tar.gz"),
		Client:   http.DefaultClient,
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Current:  h.cur.Load,
		Apply: func(st *pages.Store) {
			h.cur.Store(st)
			h.applied.Add(1)
		},
	}
	return h
}

func TestRunnerUpdate(t *testing.T) {
	src := t.TempDir()
	writeRelease(t, src, sample)
	h := newHarness(t, src)

	st, err := h.r.Update(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.cur.Load() != st || h.applied.Load() != 1 {
		t.Fatal("new pages not applied")
	}
	if _, ok := st.Resolve("tar", "", "it"); !ok {
		t.Error("tar missing from update")
	}
	saved, err := pages.Load(h.r.DataFile)
	if err != nil {
		t.Fatalf("update not persisted: %v", err)
	}
	if saved.Info().SHA256 != st.Info().SHA256 || st.Info().SHA256 == "" {
		t.Errorf("persisted sha %q, served %q", saved.Info().SHA256, st.Info().SHA256)
	}
	s := h.r.Status()
	if !s.Enabled || s.LastUpdate.IsZero() || s.LastError != "" {
		t.Errorf("status after update: %+v", s)
	}

	// Same release again: nothing changes.
	if _, err := h.r.Update(context.Background()); !errors.Is(err, ErrUnchanged) {
		t.Fatalf("second update: %v", err)
	}
	if h.applied.Load() != 1 {
		t.Error("unchanged release applied again")
	}
}

func TestRunnerKeepsPagesOnFailure(t *testing.T) {
	src := t.TempDir()
	writeRelease(t, src, sample)
	h := newHarness(t, src)
	if _, err := h.r.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	good := h.cur.Load()

	// Corrupt archive: checksum mismatch.
	files := maps.Clone(sample)
	files["pages/common/ls.md"] = "# ls\n\n> List.\n"
	writeRelease(t, src, files)
	os.WriteFile(filepath.Join(src, ArchiveAsset), []byte("not a zip"), 0o644)
	if _, err := h.r.Update(context.Background()); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("corrupt archive: %v", err)
	}
	if h.cur.Load() != good {
		t.Fatal("pages replaced after a failed update")
	}
	if h.r.Status().LastError == "" {
		t.Error("failure not reported in status")
	}

	// A release that drops most pages is refused.
	writeRelease(t, src, map[string]string{"pages/common/ls.md": "# ls\n\n> List.\n"})
	if _, err := h.r.Update(context.Background()); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("shrunken release: %v", err)
	}
	// A release with no pages at all is refused.
	writeRelease(t, src, map[string]string{"README.md": "hi"})
	if _, err := h.r.Update(context.Background()); err == nil {
		t.Fatal("empty release accepted")
	}
	if h.cur.Load() != good {
		t.Fatal("pages replaced after a refused update")
	}

	// Unreachable source.
	h.r.Source = filepath.Join(src, "missing")
	if _, err := h.r.Update(context.Background()); err == nil {
		t.Fatal("missing source accepted")
	}
	if h.cur.Load() != good {
		t.Fatal("pages replaced after a failed download")
	}
}

func TestRunnerChecksSumsFirst(t *testing.T) {
	src := t.TempDir()
	z := writeRelease(t, src, sample)
	var archiveHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + SumsAsset:
			io.WriteString(w, sumLine(z, ArchiveAsset))
		case "/" + ArchiveAsset:
			archiveHits.Add(1)
			w.Write(z)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h := newHarness(t, srv.URL)
	if _, err := h.r.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.r.Update(context.Background()); !errors.Is(err, ErrUnchanged) {
		t.Fatal(err)
	}
	if n := archiveHits.Load(); n != 1 {
		t.Errorf("archive downloaded %d times, want 1", n)
	}
}

func TestRunnerReadOnlyDataDir(t *testing.T) {
	src := t.TempDir()
	writeRelease(t, src, sample)
	h := newHarness(t, src)
	h.r.DataFile = filepath.Join(src, "no", "such", "dir", "pages.tar.gz")
	if _, err := h.r.Update(context.Background()); err != nil {
		t.Fatalf("update must succeed in memory: %v", err)
	}
	if h.applied.Load() != 1 {
		t.Error("not applied")
	}
}

func TestRunnerReloadsChangedFile(t *testing.T) {
	src := t.TempDir()
	writeRelease(t, src, sample)

	// Another process (tldr-server update) writes the data file.
	other := newHarness(t, src)
	h := newHarness(t, src)
	other.r.DataFile = h.r.DataFile
	h.r.reloadIfChanged() // records the missing file
	if _, err := other.r.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.r.reloadIfChanged()
	if h.applied.Load() != 1 || h.cur.Load() == nil {
		t.Fatal("changed data file not loaded")
	}
	h.r.reloadIfChanged()
	if h.applied.Load() != 1 {
		t.Error("unchanged data file reloaded")
	}

	// An invalid file is ignored.
	os.WriteFile(h.r.DataFile, []byte("garbage"), 0o644)
	good := h.cur.Load()
	h.r.reloadIfChanged()
	if h.cur.Load() != good {
		t.Error("invalid data file applied")
	}
}

func TestFirstCheck(t *testing.T) {
	h := newHarness(t, "")
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	// No pages yet, or old pages: soon after start, never immediately.
	for _, updated := range []time.Time{{}, now.Add(-30 * 24 * time.Hour)} {
		files := map[string]string{"pages/common/a.md": "# a\n\n> A.\n"}
		st := storeWithInfo(t, files, pages.Info{UpdatedAt: updated})
		h.cur.Store(st)
		next := h.r.firstCheck(now)
		if next.Before(now.Add(startDelay)) || next.After(now.Add(2*startDelay)) {
			t.Errorf("updated %v: first check at %v", updated, next)
		}
	}
	// Fresh pages: when they are due.
	st := storeWithInfo(t, map[string]string{"pages/common/a.md": "# a\n\n> A.\n"}, pages.Info{UpdatedAt: now.Add(-time.Hour)})
	h.cur.Store(st)
	if next := h.r.firstCheck(now); !next.Equal(now.Add(23 * time.Hour)) {
		t.Errorf("fresh pages: first check at %v", next)
	}
}

func storeWithInfo(t *testing.T, files map[string]string, info pages.Info) *pages.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p.tar.gz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Repack(makeZip(t, files), info, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	st, err := pages.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRunnerRun(t *testing.T) {
	src := t.TempDir()
	writeRelease(t, src, sample)
	h := newHarness(t, src)
	h.r.Interval = time.Hour
	h.r.delay = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.r.Run(ctx)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for h.applied.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if h.applied.Load() != 1 {
		t.Fatal("scheduled update did not run")
	}
	s := h.r.Status()
	if s.LastUpdate.IsZero() || !s.NextCheck.After(time.Now().Add(50*time.Minute)) {
		t.Errorf("status after scheduled update: %+v", s)
	}
}

func TestVersionFromMirrorPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "v2.3")
	os.Mkdir(dir, 0o755)
	writeRelease(t, dir, sample)
	rel, err := Fetch(context.Background(), nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "v2.3" {
		t.Errorf("version = %q", rel.Version)
	}
	writeRelease(t, root, sample)
	if rel, _ := Fetch(context.Background(), nil, root); rel.Version != "" {
		t.Errorf("version from an unversioned path: %q", rel.Version)
	}
}
