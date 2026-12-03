package main

import (
	"bytes"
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
	if code, _, _ := runCmd(t, "update"); code != 2 {
		t.Errorf("update: %d", code)
	}

	code, out, errOut := runCmd(t, "query", "tar")
	if code != 0 || !strings.Contains(out, "Archiving utility.") || strings.Contains(out, "\x1b") {
		t.Errorf("query: %d %q %q", code, out, errOut)
	}
	code, out, _ = runCmd(t, "query", "-L", "it", "tar", "-p", "linux")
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
