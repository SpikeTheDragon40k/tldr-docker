// Package tui is the interactive terminal interface served over SSH: a
// search box with live results, a page preview, full-screen pages with
// "See also" links and history, and platform and language switching.
// It is read-only and only ever displays sanitized page content.
package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

const (
	resultLimit = 200
	narrowWidth = 80 // below this, one pane at a time
	listWidth   = 28
)

type mode int

const (
	modeSearch mode = iota // search box and results (with preview when wide)
	modePage               // one page, full screen
	modeLang               // language picker
	modeHelp               // key help
)

// Options configure a session.
type Options struct {
	Store    func() *pages.Store // current pages; may change between calls
	Platform string              // preferred platform, "" for auto
	Lang     string
	Color    bool
	Version  string                   // server version for the status bar
	LangName func(code string) string // native language name; nil shows codes
	Renderer *lipgloss.Renderer
}

type model struct {
	opts  Options
	st    styles
	color bool

	width, height int
	mode, back    mode // back: mode to return to from help or the picker

	input    textinput.Model
	results  []string
	cursor   int
	offset   int
	platform string // "" for auto
	lang     string

	page    *pages.Result
	links   []string
	view    viewport.Model
	history []string // previous pages, for Esc/Backspace

	searchPending bool

	// The preview is rendered only when what it shows changes.
	previewKey, previewBody string

	langs     []string // language picker entries
	langPick  int
	lastQuery string
}

// New returns the interface model.
func New(o Options) tea.Model {
	in := textinput.New()
	in.Placeholder = "search commands…"
	in.Prompt = "/ "
	in.CharLimit = pages.MaxQueryLen
	in.Focus()
	m := &model{
		opts:     o,
		st:       newStyles(o.Renderer),
		color:    o.Color,
		input:    in,
		platform: o.Platform,
		lang:     o.Lang,
		width:    80,
		height:   24,
	}
	m.input.PromptStyle = m.st.dim
	m.search()
	return m
}

func (m *model) store() *pages.Store { return m.opts.Store() }

func (m *model) Init() tea.Cmd { return nil }

// search refreshes the results for the current query. An empty query lists
// commands alphabetically.
func (m *model) search() {
	q := strings.TrimSpace(pages.Sanitize(m.input.Value()))
	m.lastQuery = q
	st := m.store()
	if q == "" {
		names := st.Names()
		m.results = names[:min(len(names), resultLimit)]
	} else {
		m.results = st.Search(q, resultLimit)
	}
	m.cursor, m.offset = 0, 0
}

func (m *model) selected() string {
	if m.cursor < len(m.results) {
		return m.results[m.cursor]
	}
	return ""
}

// open shows name full screen, pushing the current page on the history.
func (m *model) open(name string, push bool) {
	r, ok := m.store().Resolve(name, m.platform, m.lang)
	if !ok {
		return
	}
	if push && m.page != nil && m.mode == modePage {
		m.history = append(m.history, m.page.Name)
		if len(m.history) > 100 {
			m.history = m.history[1:]
		}
	}
	m.page = r
	m.mode = modePage
	m.input.Blur()
	m.layoutPage()
	m.view.GotoTop()
}

func (m *model) layoutPage() {
	if m.page == nil {
		return
	}
	body, links := m.renderPage(m.page, m.width-2)
	m.links = links
	m.view.Width, m.view.Height = m.width, max(m.height-1, 1)
	m.view.SetContent(body)
}

// cyclePlatform moves to the next platform: the page's own platforms on a
// page, otherwise auto followed by every platform.
func (m *model) cyclePlatform() {
	var list []string
	if m.mode == modePage && m.page != nil {
		list = m.store().CommandPlatforms(m.page.Name)
		cur := m.page.Platform
		if i := slices.Index(list, cur); i >= 0 && len(list) > 1 {
			m.platform = list[(i+1)%len(list)]
			m.open(m.page.Name, false)
		}
		return
	}
	list = append([]string{""}, m.store().Platforms()...)
	i := slices.Index(list, m.platform)
	m.platform = list[(i+1)%len(list)]
}

func (m *model) openLangPicker() {
	name := m.selected()
	platform := m.platform
	if m.mode == modePage && m.page != nil {
		name, platform = m.page.Name, m.page.Platform
	}
	if name == "" {
		m.langs = m.store().Languages()
	} else {
		m.langs = m.store().CommandLanguages(name, platform)
	}
	if len(m.langs) == 0 {
		return
	}
	m.langPick = max(slices.Index(m.langs, m.lang), 0)
	m.back, m.mode = m.mode, modeLang
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = max(msg.Width, 20), max(msg.Height, 5)
		m.layoutPage()
		return m, nil
	case searchMsg:
		m.searchPending = false
		if strings.TrimSpace(pages.Sanitize(m.input.Value())) != m.lastQuery {
			m.search()
		}
		return m, nil
	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			return m, tea.Quit
		}
		switch m.mode {
		case modeHelp:
			m.mode = m.back
			return m, nil
		case modeLang:
			return m.updateLang(msg)
		case modePage:
			return m.updatePage(msg)
		default:
			return m.updateSearch(msg)
		}
	}
	return m, nil
}

func (m *model) updateLang(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		m.langPick = max(m.langPick-1, 0)
	case "down", "j":
		m.langPick = min(m.langPick+1, len(m.langs)-1)
	case "enter":
		m.lang = m.langs[m.langPick]
		m.mode = m.back
		if m.mode == modePage && m.page != nil {
			m.open(m.page.Name, false)
		}
	case "esc", "q", "ctrl+l":
		m.mode = m.back
	}
	return m, nil
}

func (m *model) updatePage(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k := msg.String(); k {
	case "q":
		return m, tea.Quit
	case "esc", "backspace", "h", "left":
		if n := len(m.history); n > 0 {
			name := m.history[n-1]
			m.history = m.history[:n-1]
			m.open(name, false)
		} else {
			m.mode, m.page = modeSearch, nil
			m.input.Focus()
		}
	case "/":
		m.mode, m.page, m.history = modeSearch, nil, nil
		m.input.Focus()
		m.input.SetValue("")
		m.search()
	case "tab":
		m.cyclePlatform()
	case "ctrl+l":
		m.openLangPicker()
	case "r":
		m.open(m.store().Random(), true)
	case "?":
		m.back, m.mode = m.mode, modeHelp
	case "g", "home":
		m.view.GotoTop()
	case "G", "end":
		m.view.GotoBottom()
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if i := int(k[0] - '1'); i < len(m.links) {
			m.open(m.links[i], true)
		}
	default:
		var cmd tea.Cmd
		m.view, cmd = m.view.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	typing := m.input.Focused()
	switch k := msg.String(); {
	case k == "up" || (!typing && k == "k") || k == "ctrl+p":
		m.cursor = max(m.cursor-1, 0)
		return m, nil
	case k == "down" || (!typing && k == "j") || k == "ctrl+n":
		m.cursor = min(m.cursor+1, max(len(m.results)-1, 0))
		return m, nil
	case k == "pgup":
		m.cursor = max(m.cursor-m.listHeight(), 0)
		return m, nil
	case k == "pgdown":
		m.cursor = min(m.cursor+m.listHeight(), max(len(m.results)-1, 0))
		return m, nil
	case k == "enter":
		if n := m.selected(); n != "" {
			m.history = nil
			m.open(n, false)
		}
		return m, nil
	case k == "esc":
		if typing && m.input.Value() != "" {
			m.input.SetValue("")
			m.search()
		} else {
			m.input.Blur()
		}
		return m, nil
	case k == "tab":
		m.cyclePlatform()
		return m, nil
	case k == "ctrl+l":
		m.openLangPicker()
		return m, nil
	case !typing && k == "/":
		m.input.Focus()
		return m, nil
	case !typing && k == "q":
		return m, tea.Quit
	case !typing && k == "r":
		m.history = nil
		m.open(m.store().Random(), false)
		return m, nil
	case !typing && k == "?":
		m.back, m.mode = m.mode, modeHelp
		return m, nil
	case k == "?" && m.input.Value() == "":
		m.back, m.mode = m.mode, modeHelp
		return m, nil
	}
	if !typing {
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	// Search at most every searchDelay, however fast keys arrive (a paste
	// is hundreds of keys): searching every page is the expensive part.
	if !m.searchPending && strings.TrimSpace(pages.Sanitize(m.input.Value())) != m.lastQuery {
		m.searchPending = true
		return m, tea.Batch(cmd, tea.Tick(searchDelay, func(time.Time) tea.Msg { return searchMsg{} }))
	}
	return m, cmd
}

// searchMsg runs a pending search.
type searchMsg struct{}

const searchDelay = 50 * time.Millisecond

func (m *model) listHeight() int { return max(m.height-3, 1) }

// --- view ---

func (m *model) View() string {
	var body string
	switch m.mode {
	case modePage:
		body = m.view.View()
	case modeHelp:
		body = m.helpView()
	case modeLang:
		body = m.langView()
	default:
		body = m.searchView()
	}
	return lipgloss.JoinVertical(lipgloss.Left, fit(body, m.width, m.height-1), m.statusBar())
}

// fit pads or cuts s to exactly h lines of at most w cells.
func fit(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i, l := range lines {
		if lipgloss.Width(l) > w {
			lines[i] = truncate(l, w)
		}
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, w int) string {
	return lipgloss.NewStyle().MaxWidth(w).Render(s)
}

func (m *model) searchView() string {
	h := m.listHeight()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+h {
		m.offset = m.cursor - h + 1
	}
	wide := m.width >= narrowWidth
	lw := m.width
	if wide {
		lw = listWidth
	}

	var list []string
	list = append(list, truncate(m.input.View(), lw), m.st.dim.Render(strings.Repeat("─", lw)))
	if len(m.results) == 0 {
		list = append(list, m.st.dim.Render("No matches."))
	}
	st := m.store()
	for i := m.offset; i < min(m.offset+h, len(m.results)); i++ {
		name := m.results[i]
		text := name
		if !wide {
			if sum := st.Summary(name, m.lang); sum != "" {
				text += "  " + m.st.dim.Render(sum)
			}
		}
		text = truncate(text, lw-2)
		if i == m.cursor {
			list = append(list, m.st.selected.Render("> "+padRight(name, lw-2)))
			continue
		}
		list = append(list, "  "+text)
	}
	left := strings.Join(list, "\n")
	if !wide {
		return left
	}

	preview := ""
	if n := m.selected(); n != "" {
		key := fmt.Sprintf("%s|%s|%s|%d|%p", n, m.platform, m.lang, m.width-lw-3, st)
		if key != m.previewKey {
			m.previewKey, m.previewBody = key, ""
			if r, ok := st.Resolve(n, m.platform, m.lang); ok {
				m.previewBody, _ = m.renderPage(r, m.width-lw-3)
			}
		}
		preview = m.previewBody
	}
	left = fit(left, lw, m.height-1)
	sep := fit(strings.Repeat("│\n", m.height-1), 1, m.height-1)
	return lipgloss.JoinHorizontal(lipgloss.Top, padLines(left, lw), m.st.border.Render(sep), " ", preview)
}

func padRight(s string, w int) string {
	if n := lipgloss.Width(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return truncate(s, w)
}

func padLines(s string, w int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = padRight(l, w)
	}
	return strings.Join(lines, "\n")
}

func (m *model) langView() string {
	var b strings.Builder
	b.WriteString(m.st.title.Render("Language") + "\n\n")
	h := max(m.height-8, 3) // box border, title and hint
	from := min(max(m.langPick-h/2, 0), max(len(m.langs)-h, 0))
	for i := from; i < min(from+h, len(m.langs)); i++ {
		l := m.langs[i]
		if m.opts.LangName != nil {
			if n := m.opts.LangName(l); n != "" && n != l {
				l = n + " " + m.st.dim.Render("("+l+")")
			}
		}
		if i == m.langPick {
			b.WriteString(m.st.selected.Render("> "+l) + "\n")
		} else {
			b.WriteString("  " + l + "\n")
		}
	}
	b.WriteString("\n" + m.st.dim.Render("↑↓ choose · Enter apply · Esc cancel"))
	return m.st.box.Render(b.String())
}

var helpText = [][2]string{
	{"type", "search commands"},
	{"↑ ↓  j k", "move (j k when the search box is not focused)"},
	{"Enter", "open the page full screen"},
	{"Esc", "clear search / back"},
	{"/", "focus search"},
	{"1-9", "open a \"See also\" page"},
	{"g G", "top / bottom of a page"},
	{"Tab", "cycle platform"},
	{"Ctrl+L", "choose language"},
	{"r", "random page"},
	{"?", "this help"},
	{"q  Ctrl+C", "quit"},
}

func (m *model) helpView() string {
	var b strings.Builder
	b.WriteString(m.st.title.Render("tldr keys") + "\n\n")
	for _, h := range helpText {
		b.WriteString(m.st.statusKey.Render(padRight(h[0], 11)) + " " + h[1] + "\n")
	}
	b.WriteString("\n" + m.st.dim.Render("Pages: CC BY-SA 4.0, github.com/tldr-pages/tldr · press any key"))
	return m.st.box.Render(b.String())
}

func (m *model) statusBar() string {
	info := m.store().Info()
	platform := m.platform
	if m.mode == modePage && m.page != nil {
		platform = m.page.Platform
	} else if platform == "" {
		platform = "auto"
	}
	lang := m.lang
	if m.mode == modePage && m.page != nil {
		lang = m.page.Lang
	}
	parts := []string{
		m.st.statusKey.Render(" tldr"),
		platform,
		lang,
		"pages " + info.Version,
	}
	if !info.UpdatedAt.IsZero() {
		parts = append(parts, "updated "+info.UpdatedAt.UTC().Format(time.DateOnly))
	}
	left := strings.Join(parts, " · ")
	right := "? help  q quit "
	if m.mode == modePage && m.view.TotalLineCount() > m.view.Height {
		right = fmt.Sprintf("%d%%  ", int(m.view.ScrollPercent()*100)) + right
	}
	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return m.st.status.Render(truncate(left+strings.Repeat(" ", gap)+right, m.width))
}
