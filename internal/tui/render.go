package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// styles holds the lipgloss styles of one session. Colors adapt to the
// terminal background; with color off every style is plain.
type styles struct {
	title, desc, example, command, placeholder, code, link lipgloss.Style
	notice, dim, selected, match, status, statusKey, box   lipgloss.Style
	border                                                 lipgloss.Style
}

func newStyles(r *lipgloss.Renderer) styles {
	c := func(light, dark string) lipgloss.TerminalColor {
		return lipgloss.AdaptiveColor{Light: light, Dark: dark}
	}
	s := r.NewStyle
	return styles{
		title:       s().Bold(true),
		desc:        s(),
		example:     s().Foreground(c("#1a7f37", "#7ee787")),
		command:     s().Foreground(c("#0550ae", "#79c0ff")),
		placeholder: s().Foreground(c("#8250df", "#d2a8ff")).Underline(true),
		code:        s().Bold(true),
		link:        s().Underline(true),
		notice:      s().Foreground(c("#9a6700", "#e3b341")),
		dim:         s().Foreground(c("#57606a", "#8b949e")),
		selected:    s().Bold(true).Reverse(true),
		match:       s().Bold(true),
		status:      s().Foreground(c("#24292f", "#c9d1d9")).Background(c("#d0d7de", "#30363d")),
		statusKey:   s().Bold(true),
		box:         s().Border(lipgloss.RoundedBorder()).BorderForeground(c("#8c959f", "#484f58")).Padding(0, 1),
		border:      s().Foreground(c("#8c959f", "#484f58")),
	}
}

// renderPage renders a resolved page wrapped to width. It also returns the
// pages the description links to ("See also"), in order of appearance.
func (m *model) renderPage(r *pages.Result, width int) (string, []string) {
	st := m.st
	width = max(width, 20)
	var b strings.Builder
	var links []string
	seen := map[string]bool{}
	line := func(s string, indent int) {
		b.WriteString(lipgloss.NewStyle().Width(width).PaddingLeft(indent).Render(s))
		b.WriteString("\n")
	}

	for _, n := range noticesFor(r) {
		line(st.notice.Render(n), 2)
		b.WriteString("\n")
	}
	line(st.title.Render(r.Page.Title), 2)
	b.WriteString("\n")
	for _, d := range r.Page.Description {
		line(m.inline(d, st.desc), 2)
		for _, sp := range d {
			if sp.IsCode() {
				n := pages.NormalizeName(sp.Text)
				if n != r.Name && !seen[n] && m.store().Has(n) {
					seen[n] = true
					links = append(links, n)
				}
			}
		}
	}
	for _, ex := range r.Page.Examples {
		b.WriteString("\n")
		line(st.example.Render("- ")+m.inline(ex.Description, st.example)+st.example.Render(":"), 2)
		line(m.command(ex.Command), 4)
	}
	if len(links) > 0 {
		b.WriteString("\n")
		var parts []string
		for i, l := range links {
			if i < 9 {
				parts = append(parts, st.dim.Render("["+string(rune('1'+i))+"]")+" "+st.code.Render(l))
			}
		}
		line(st.dim.Render("See also: ")+strings.Join(parts, "  "), 2)
	}
	return strings.TrimRight(b.String(), "\n"), links
}

func (m *model) inline(spans []pages.Inline, base lipgloss.Style) string {
	var b strings.Builder
	for _, sp := range spans {
		switch {
		case sp.IsCode():
			b.WriteString(m.st.code.Inherit(base).Render(sp.Text))
		case sp.IsLink():
			b.WriteString(m.st.link.Inherit(base).Render(sp.Text))
		default:
			b.WriteString(base.Render(sp.Text))
		}
	}
	return b.String()
}

func (m *model) command(tokens []pages.Token) string {
	var b strings.Builder
	for _, t := range tokens {
		if t.Placeholder {
			if m.color {
				b.WriteString(m.st.placeholder.Render(t.Text))
			} else {
				b.WriteString("{{" + t.Text + "}}")
			}
		} else {
			b.WriteString(m.st.command.Render(t.Text))
		}
	}
	return b.String()
}

func noticesFor(r *pages.Result) []string {
	var out []string
	if r.LangFallback() {
		out = append(out, "Not translated to "+r.RequestedLang+" yet; showing "+r.Lang+".")
	}
	if r.PlatformFallback() {
		out = append(out, "No "+r.RequestedPlatform+" page; showing "+r.Platform+".")
	}
	return out
}
