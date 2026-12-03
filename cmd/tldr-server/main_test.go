package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCmd(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestCommands(t *testing.T) {
	t.Setenv("TLDR_PAGES_FILE", "../../testdata/pages")
	t.Setenv("TLDR_DATA_DIR", t.TempDir())

	if code, out, _ := runCmd(t, "version"); code != 0 || !strings.HasPrefix(out, "tldr-server ") {
		t.Errorf("version: %d %q", code, out)
	}
	if code, out, _ := runCmd(t, "help"); code != 0 || !strings.Contains(out, "healthcheck") {
		t.Errorf("help: %d", code)
	}
	if code, _, _ := runCmd(t, "bogus"); code != 2 {
		t.Errorf("unknown command: %d", code)
	}

	code, out, errOut := runCmd(t, "query", "tar")
	if code != 0 || !strings.Contains(out, "Archiving utility.") || strings.Contains(out, "\x1b") {
		t.Errorf("query: %d %q %q", code, out, errOut)
	}
	code, out, _ = runCmd(t, "query", "-L", "it", "tar", "-p", "osx")
	if code != 0 || !strings.Contains(out, "Utility di archiviazione.") {
		t.Errorf("query -L it: %d %q", code, out)
	}
	if code, out, _ = runCmd(t, "query", "-color", "tar"); code != 0 || !strings.Contains(out, "\x1b[") {
		t.Errorf("query -color: %d", code)
	}
	if code, _, _ := runCmd(t, "query", "missing"); code != 1 {
		t.Errorf("query missing: %d", code)
	}
	if code, _, _ := runCmd(t, "query"); code != 2 {
		t.Errorf("query without command: %d", code)
	}
	if code, _, _ := runCmd(t, "query", "-L", "../x", "tar"); code != 2 {
		t.Errorf("query bad language: %d", code)
	}
}

func TestConfigError(t *testing.T) {
	t.Setenv("TLDR_HTTP_PORT", "nope")
	if code, _, errOut := runCmd(t, "version"); code != 2 || !strings.Contains(errOut, "TLDR_HTTP_PORT") {
		t.Errorf("bad config: %d %q", code, errOut)
	}
}

func TestHealthcheckFailsWithoutServer(t *testing.T) {
	t.Setenv("TLDR_HTTP_PORT", "1")
	if code, _, _ := runCmd(t, "healthcheck"); code != 1 {
		t.Errorf("healthcheck: %d", code)
	}
}

// writeRelease packs a pages directory as an upstream release in dir.
func writeRelease(t *testing.T, pagesDir, dir string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(pagesDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(pagesDir, p)
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	os.WriteFile(filepath.Join(dir, "tldr.zip"), buf.Bytes(), 0o644)
	os.WriteFile(filepath.Join(dir, "tldr.sha256sums"), []byte(hex.EncodeToString(sum[:])+"  tldr.zip\n"), 0o644)
}

func TestUpdate(t *testing.T) {
	src, data := t.TempDir(), t.TempDir()
	writeRelease(t, "../../testdata/pages", src)
	t.Setenv("TLDR_PAGES_FILE", "../../testdata/pages")
	t.Setenv("TLDR_DATA_DIR", data)
	t.Setenv("TLDR_SOURCE_URL", src)

	code, out, errOut := runCmd(t, "update")
	if code != 0 || !strings.Contains(out, "updated pages") {
		t.Fatalf("update: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(data, "pages.tar.gz")); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runCmd(t, "update"); code != 0 || !strings.Contains(out, "up to date") {
		t.Errorf("second update: %d %q", code, out)
	}
	// The data directory now takes precedence and works for lookups.
	if code, out, _ := runCmd(t, "query", "-L", "it", "tar"); code != 0 || !strings.Contains(out, "Utility di archiviazione.") {
		t.Errorf("query after update: %d %q", code, out)
	}

	// A missing source fails without touching the saved pages.
	t.Setenv("TLDR_SOURCE_URL", filepath.Join(src, "missing"))
	if code, _, _ := runCmd(t, "update"); code != 1 {
		t.Errorf("update from missing source: %d", code)
	}
	if code, _, _ := runCmd(t, "query", "tar"); code != 0 {
		t.Errorf("query after failed update: %d", code)
	}

	// An unwritable data directory is an error for the update command.
	t.Setenv("TLDR_SOURCE_URL", src)
	t.Setenv("TLDR_DATA_DIR", filepath.Join(data, "missing"))
	if code, _, _ := runCmd(t, "update"); code != 1 {
		t.Errorf("update into a missing directory: %d", code)
	}
}
