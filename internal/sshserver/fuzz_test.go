package sshserver

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// FuzzParseCommand: whatever a client sends, an accepted request only
// carries safe values.
func FuzzParseCommand(f *testing.F) {
	for _, s := range []string{"tar", "git commit -p linux", "-- -s archive", "--theme light -L it", "tar; id", "$(id)", "-p", "a\x00b", "--platform=../x tar"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, cmd string) {
		r, err := parseCommand(cmd)
		if err != nil {
			return
		}
		switch r.action {
		case actionPage:
			if !nameRe.MatchString(r.name) {
				t.Fatalf("unsafe page name %q from %q", r.name, cmd)
			}
		case actionSearch:
			if utf8.RuneCountInString(r.name) > pages.MaxQueryLen || pages.Sanitize(r.name) != r.name {
				t.Fatalf("unsafe query %q", r.name)
			}
		default:
			if r.name != "" {
				t.Fatalf("name %q for action %v", r.name, r.action)
			}
		}
		if r.platform != "" && !pages.ValidPlatform(r.platform) {
			t.Fatalf("platform %q", r.platform)
		}
		if r.lang != "" && !pages.ValidLang(r.lang) {
			t.Fatalf("lang %q", r.lang)
		}
		if r.theme != "" && r.theme != "light" && r.theme != "dark" {
			t.Fatalf("theme %q", r.theme)
		}
		safe := r.platform + r.lang
		if r.action == actionPage {
			safe += r.name // search text is never executed, only matched
		}
		if strings.ContainsAny(safe, "/\\;$`|&<>\n\r") {
			t.Fatalf("metacharacter in %+v", r)
		}
	})
}

func FuzzSanitizeTerm(f *testing.F) {
	f.Add("xterm-256color")
	f.Add("\x1b]0;x\x07")
	f.Fuzz(func(t *testing.T, s string) {
		out := sanitizeTerm(s)
		for _, c := range out {
			if c < 0x20 || c > 0x7e || c == ' ' {
				t.Fatalf("unsafe TERM %q", out)
			}
		}
	})
}
