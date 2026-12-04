package render

import (
	"bytes"
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// FuzzRender checks that no page content can put control characters or
// escape sequences on a terminal, and that rendering never panics.
func FuzzRender(f *testing.F) {
	f.Add([]byte("# tar\n\n> Archive.\n\n- Create:\n\n`tar cf {{a}} {{b}}`\n"))
	f.Add([]byte("# x\x1b]0;owned\x07\n> \u202e\x9b2J `\x1b[31m`\n- {{\n`{{{{}}}}}`\n"))
	f.Add([]byte("- <https://x> \n`\\{\\{a}}`"))
	f.Fuzz(func(t *testing.T, src []byte) {
		p := pages.Parse(src)
		r := &pages.Result{Page: p, Name: "x", Platform: "common", Lang: "en", RequestedLang: "en"}
		var plain bytes.Buffer
		if err := Text(&plain, r, false); err != nil {
			t.Fatal(err)
		}
		out := plain.Bytes()
		if !utf8.Valid(out) {
			t.Fatalf("invalid UTF-8: %q", out)
		}
		for _, c := range string(out) {
			if (c < 0x20 && c != '\n') || (c >= 0x7f && c <= 0x9f) || (c >= 0x202a && c <= 0x202e) || (c >= 0x2066 && c <= 0x2069) {
				t.Fatalf("control character %U in plain output: %q", c, out)
			}
		}
		var col bytes.Buffer
		Text(&col, r, true)
		// With color, the only ESC bytes are our own SGR sequences.
		s := col.String()
		for i := 0; i < len(s); i++ {
			if s[i] == 0x1b {
				j := i + 1
				if j >= len(s) || s[j] != '[' {
					t.Fatalf("non-SGR escape at %d: %q", i, s)
				}
				for j++; j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == ';'); j++ {
				}
				if j >= len(s) || s[j] != 'm' {
					t.Fatalf("non-SGR escape at %d: %q", i, s)
				}
			}
		}
		if _, err := json.Marshal(JSON(r)); err != nil {
			t.Fatal(err)
		}
	})
}
