package pages

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Sanitize removes characters that could be used to inject terminal escape
// sequences or visually spoof text: C0/C1 control characters (including ESC),
// DEL and Unicode bidirectional controls. Tabs become spaces.
//
// Page content is untrusted (the pages source is configurable), so every line
// is sanitized once at parse time and all renderers work on clean text.
func Sanitize(s string) string {
	// Invalid UTF-8 bytes in 0x80-0x9F can act as C1 controls on 8-bit
	// terminals: replace them first.
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	clean := true
	for _, r := range s {
		if unsafeRune(r) || r == '\t' {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteByte(' ')
		case unsafeRune(r):
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func unsafeRune(r rune) bool {
	if unicode.IsControl(r) { // C0, DEL, C1
		return true
	}
	switch {
	case r == 0x061C, // arabic letter mark
		r == 0x200E, r == 0x200F, // LRM, RLM
		r >= 0x202A && r <= 0x202E, // LRE..RLO
		r >= 0x2066 && r <= 0x2069: // LRI..PDI
		return true
	}
	return false
}

// SanitizeText sanitizes multi-line text, keeping line breaks.
func SanitizeText(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = Sanitize(strings.TrimSuffix(l, "\r"))
	}
	return strings.Join(lines, "\n")
}
