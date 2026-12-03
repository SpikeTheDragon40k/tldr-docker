package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func sumLine(data []byte, name string) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:]) + "  " + name + "\n"
}

var sample = map[string]string{
	"pages/common/tar.md":    "# tar\n\n> Archiving utility.\n",
	"pages.en/common/tar.md": "# tar\n\n> Archiving utility.\n",
	"pages.it/common/tar.md": "# tar\n\n> Archiviazione.\n",
	"pages/linux/apt.md":     "# apt\n\n> Packages.\n",
	"LICENSE.md":             "CC BY-SA 4.0\n",
	"index.json":             "{}",
}

func TestChecksumFor(t *testing.T) {
	sums := []byte("abc  other\n" + strings.Repeat("a", 64) + " *tldr.zip\n")
	if got, err := checksumFor(sums, "tldr.zip"); err != nil || got != strings.Repeat("a", 64) {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := checksumFor([]byte("xyz  tldr.zip\n"), "tldr.zip"); err == nil {
		t.Error("malformed checksum accepted")
	}
	if _, err := checksumFor([]byte(""), "tldr.zip"); err == nil {
		t.Error("missing checksum accepted")
	}
}

func TestRepackAndLoad(t *testing.T) {
	info := pages.Info{Version: "v9.9", UpdatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	var a, b bytes.Buffer
	if err := Repack(makeZip(t, sample), info, &a); err != nil {
		t.Fatal(err)
	}
	if err := Repack(makeZip(t, sample), info, &b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("repack is not deterministic")
	}
	p := filepath.Join(t.TempDir(), "pages.tar.gz")
	os.WriteFile(p, a.Bytes(), 0o644)
	s, err := pages.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.Info().Version != "v9.9" || s.PageCount() != 3 {
		t.Errorf("loaded %v with %d pages", s.Info(), s.PageCount())
	}
}

func TestRepackRejectsUnsafeArchives(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"traversal": {"../evil.md": "x"},
		"absolute":  {"/etc/passwd": "x"},
		"backslash": {`pages\common\x.md`: "x"},
		"too large": {"pages/common/big.md": strings.Repeat("a", maxEntrySize+1)},
	} {
		if err := Repack(makeZip(t, files), pages.Info{}, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := Repack([]byte("not a zip"), pages.Info{}, &bytes.Buffer{}); err == nil {
		t.Error("garbage accepted")
	}
}

func TestFetchHTTP(t *testing.T) {
	z := makeZip(t, sample)
	sums := sumLine(z, ArchiveAsset)
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest/download/{f}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/download/v2.3/"+r.PathValue("f"), http.StatusFound)
	})
	mux.HandleFunc("/releases/download/v2.3/tldr.zip", func(w http.ResponseWriter, r *http.Request) { w.Write(z) })
	mux.HandleFunc("/releases/download/v2.3/tldr.sha256sums", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sums)
	})
	mux.HandleFunc("/bad/tldr.zip", func(w http.ResponseWriter, r *http.Request) { w.Write(append(z, 0)) })
	mux.HandleFunc("/bad/tldr.sha256sums", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, sums) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	rel, err := Fetch(context.Background(), srv.Client(), srv.URL+"/releases/latest/download")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "v2.3" || !bytes.Equal(rel.Zip, z) {
		t.Errorf("version %q, %d bytes", rel.Version, len(rel.Zip))
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/bad"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Errorf("tampered archive: err = %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/missing"); err == nil {
		t.Error("missing release accepted")
	}
}

func TestFetchDirectory(t *testing.T) {
	dir := t.TempDir()
	z := makeZip(t, sample)
	os.WriteFile(filepath.Join(dir, ArchiveAsset), z, 0o644)
	os.WriteFile(filepath.Join(dir, SumsAsset), []byte(sumLine(z, ArchiveAsset)), 0o644)
	rel, err := Fetch(context.Background(), nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Version != "" || len(rel.Zip) != len(z) {
		t.Errorf("unexpected release %+v", rel.Version)
	}
}

func TestReleaseURL(t *testing.T) {
	if ReleaseURL("latest") != DefaultSource || ReleaseURL("") != DefaultSource {
		t.Error("latest")
	}
	if got := ReleaseURL("v2.3"); got != "https://github.com/tldr-pages/tldr/releases/download/v2.3" {
		t.Error(got)
	}
}
