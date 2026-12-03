package pages

import (
	"bufio"
	"bytes"
	"strings"
)

// InlineKind is the kind of an inline span in descriptive text.
type InlineKind int

const (
	// Text is plain text.
	Text InlineKind = iota
	// Code is an inline code span (`like this`).
	Code
	// Link is an autolink (<https://example.com>).
	Link
)

// Inline is one span of a description line.
type Inline struct {
	Kind InlineKind
	Text string
}

// IsCode reports whether the span is inline code.
func (i Inline) IsCode() bool { return i.Kind == Code }

// IsLink reports whether the span is a link.
func (i Inline) IsLink() bool { return i.Kind == Link }

// Token is one part of an example command: literal text or a {{placeholder}}.
type Token struct {
	Text        string
	Placeholder bool
}

// Example is one example of a page: a description and a command.
type Example struct {
	Description []Inline
	Command     []Token
	Raw         string // command as written in the page, placeholders included
}

// Page is a parsed tldr page. All text is sanitized (see Sanitize).
type Page struct {
	Title       string
	Description [][]Inline // one entry per "> " line
	MoreInfo    string     // URL from the "More information" line, if any
	Examples    []Example
}

// Parse parses a tldr page in the tldr-pages Markdown format. It is lenient:
// unknown lines are ignored and it never fails. Raw HTML has no meaning in
// the format and is kept as literal text, so renderers must escape it.
func Parse(src []byte) *Page {
	p := &Page{}
	sc := bufio.NewScanner(bytes.NewReader(src))
	sc.Buffer(make([]byte, 0, 4096), maxPageSize)
	var pending *Example
	for sc.Scan() {
		line := Sanitize(strings.TrimRight(sc.Text(), " \r"))
		switch {
		case strings.HasPrefix(line, "# ") && p.Title == "":
			p.Title = strings.TrimSpace(line[2:])
		case strings.HasPrefix(line, ">"):
			text := strings.TrimSpace(line[1:])
			if text == "" {
				continue
			}
			spans := ParseInline(text)
			p.Description = append(p.Description, spans)
			if p.MoreInfo == "" {
				for _, s := range spans {
					if s.Kind == Link {
						p.MoreInfo = s.Text
						break
					}
				}
			}
		case strings.HasPrefix(line, "- "):
			text := strings.TrimSpace(line[2:])
			text = strings.TrimSuffix(text, ":")
			p.Examples = append(p.Examples, Example{Description: ParseInline(text)})
			pending = &p.Examples[len(p.Examples)-1]
		case len(line) >= 2 && line[0] == '`' && line[len(line)-1] == '`':
			cmd := line[1 : len(line)-1]
			if pending != nil && pending.Command == nil {
				pending.Command, pending.Raw = ParseCommand(cmd), cmd
				pending = nil
			} else {
				// Command without description: keep it rather than lose it.
				p.Examples = append(p.Examples, Example{Command: ParseCommand(cmd), Raw: cmd})
			}
		}
	}
	return p
}

// Summary returns the first description line as plain text.
func (p *Page) Summary() string {
	if len(p.Description) == 0 {
		return ""
	}
	return PlainInline(p.Description[0])
}

// PlainInline flattens inline spans to plain text.
func PlainInline(spans []Inline) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// ParseInline splits text into plain text, `code` spans and <url> links.
// Only http(s) URLs become links; anything else stays text.
func ParseInline(s string) []Inline {
	var out []Inline
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, Inline{Kind: Text, Text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
				flush()
				out = append(out, Inline{Kind: Code, Text: s[i+1 : i+1+j]})
				i += j + 2
				continue
			}
		case '<':
			if j := strings.IndexByte(s[i+1:], '>'); j >= 0 {
				u := s[i+1 : i+1+j]
				if isWebURL(u) {
					flush()
					out = append(out, Inline{Kind: Link, Text: u})
					i += j + 2
					continue
				}
			}
		}
		text.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

func isWebURL(u string) bool {
	if strings.ContainsAny(u, " \"'<>`") {
		return false
	}
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")
}

// ParseCommand splits an example command into literal text and placeholders.
// "{{x}}" is a placeholder; "\{\{" and "\}\}" are literal braces. Closing
// braces directly following "}}" belong to the placeholder ("{{a}}}" → "a}").
func ParseCommand(s string) []Token {
	var out []Token
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out = append(out, Token{Text: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], `\{\{`):
			lit.WriteString("{{")
			i += 4
		case strings.HasPrefix(s[i:], `\}\}`):
			lit.WriteString("}}")
			i += 4
		case strings.HasPrefix(s[i:], "{{"):
			end := strings.Index(s[i+2:], "}}")
			if end < 0 {
				lit.WriteString(s[i:])
				i = len(s)
				continue
			}
			end += i + 2
			for end+2 < len(s) && s[end+2] == '}' {
				end++
			}
			flush()
			out = append(out, Token{Text: s[i+2 : end], Placeholder: true})
			i = end + 2
		default:
			lit.WriteByte(s[i])
			i++
		}
	}
	flush()
	return out
}
