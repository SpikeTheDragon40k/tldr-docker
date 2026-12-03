package render

import (
	"bufio"
	"io"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// ANSI SGR sequences used by the text renderer.
const (
	sgrReset       = "\x1b[0m"
	sgrBold        = "\x1b[1m"
	sgrUnderline   = "\x1b[4m"
	sgrNotice      = "\x1b[33m"  // yellow
	sgrExample     = "\x1b[32m"  // green
	sgrCommand     = "\x1b[36m"  // cyan
	sgrPlaceholder = "\x1b[3;4m" // italic + underline (on top of command color)
)

// Text writes a page as terminal text. With color, ANSI escape sequences
// are used and placeholders are shown without braces; without color,
// placeholders keep their {{braces}}. Page content is sanitized at parse
// time, so the only escape sequences in the output are the ones added here.
func Text(w io.Writer, r *pages.Result, color bool) error {
	bw := bufio.NewWriter(w)
	t := textWriter{w: bw, color: color}

	t.raw("\n")
	for _, n := range Notices(r) {
		t.raw("  ")
		t.styled(sgrNotice, n)
		t.raw("\n\n")
	}
	t.raw("  ")
	t.styled(sgrBold, r.Page.Title)
	t.raw("\n\n")
	for _, line := range r.Page.Description {
		t.raw("  ")
		t.inline(line, "")
		t.raw("\n")
	}
	for _, ex := range r.Page.Examples {
		t.raw("\n  ")
		t.start(sgrExample)
		t.raw("- ")
		t.inline(ex.Description, sgrExample)
		t.raw(":")
		t.end()
		t.raw("\n    ")
		t.command(ex.Command)
		t.raw("\n")
	}
	t.raw("\n")
	return bw.Flush()
}

type textWriter struct {
	w     *bufio.Writer
	color bool
}

func (t *textWriter) raw(s string) { t.w.WriteString(s) }

func (t *textWriter) start(sgr string) {
	if t.color {
		t.w.WriteString(sgr)
	}
}

func (t *textWriter) end() {
	if t.color {
		t.w.WriteString(sgrReset)
	}
}

func (t *textWriter) styled(sgr, s string) {
	t.start(sgr)
	t.raw(s)
	t.end()
}

// inline writes spans; base is re-applied after each styled span.
func (t *textWriter) inline(spans []pages.Inline, base string) {
	for _, s := range spans {
		switch s.Kind {
		case pages.Code:
			if t.color {
				t.styled(sgrBold, s.Text)
				t.start(base)
			} else {
				t.raw("`" + s.Text + "`")
			}
		case pages.Link:
			if t.color {
				t.styled(sgrUnderline, s.Text)
				t.start(base)
			} else {
				t.raw(s.Text)
			}
		default:
			t.raw(s.Text)
		}
	}
}

func (t *textWriter) command(tokens []pages.Token) {
	t.start(sgrCommand)
	for _, tok := range tokens {
		switch {
		case !tok.Placeholder:
			t.raw(tok.Text)
		case t.color:
			t.styled(sgrPlaceholder, tok.Text)
			t.start(sgrCommand)
		default:
			t.raw("{{" + tok.Text + "}}")
		}
	}
	t.end()
}
