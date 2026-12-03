package render

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run go test -update to create)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden file:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func resolve(t *testing.T, name, platform, lang string) *pages.Result {
	t.Helper()
	s, err := pages.Load("../../testdata/pages")
	if err != nil {
		t.Fatal(err)
	}
	r, ok := s.Resolve(name, platform, lang)
	if !ok {
		t.Fatalf("%s not found", name)
	}
	return r
}

func TestTextGolden(t *testing.T) {
	for _, tc := range []struct{ file, name, platform, lang string }{
		{"tar", "tar", "", "en"},
		{"tar-de", "tar", "", "de"},
		{"apt-osx", "apt", "osx", "en"},
		{"evil", "evil", "", "en"},
	} {
		for _, color := range []bool{true, false} {
			var buf bytes.Buffer
			if err := Text(&buf, resolve(t, tc.name, tc.platform, tc.lang), color); err != nil {
				t.Fatal(err)
			}
			suffix := ".plain.txt"
			if color {
				suffix = ".ansi.txt"
			}
			golden(t, tc.file+suffix, buf.Bytes())
		}
	}
}

// TestTextNoInjectedEscapes checks that the only escape sequences in colored
// output are the SGR codes the renderer emits itself.
func TestTextNoInjectedEscapes(t *testing.T) {
	var buf bytes.Buffer
	Text(&buf, resolve(t, "evil", "", "en"), true)
	out := buf.String()
	for _, sgr := range []string{sgrReset, sgrBold, sgrUnderline, sgrNotice, sgrExample, sgrCommand, sgrPlaceholder} {
		out = strings.ReplaceAll(out, sgr, "")
	}
	if strings.ContainsAny(out, "\x1b\x07\u202e") {
		t.Errorf("output contains control characters from page content: %q", out)
	}
	buf.Reset()
	Text(&buf, resolve(t, "evil", "", "en"), false)
	if strings.ContainsAny(buf.String(), "\x1b\x07") {
		t.Errorf("plain output contains escape characters: %q", buf.String())
	}
}

func TestJSONGolden(t *testing.T) {
	for _, tc := range []struct{ file, name, platform, lang string }{
		{"tar", "tar", "common", "it"},
		{"evil", "evil", "common", "en"},
	} {
		data, err := json.MarshalIndent(JSON(resolve(t, tc.name, tc.platform, tc.lang)), "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		golden(t, tc.file+".json", append(data, '\n'))
	}
}

func TestSourceURL(t *testing.T) {
	if got := SourceURL(resolve(t, "gzip", "", "pt_BR")); got != UpstreamRepo+"/blob/main/pages.pt_BR/common/gzip.md" {
		t.Errorf("got %s", got)
	}
	if got := SourceURL(resolve(t, "apt", "", "en")); got != UpstreamRepo+"/blob/main/pages/linux/apt.md" {
		t.Errorf("got %s", got)
	}
}
