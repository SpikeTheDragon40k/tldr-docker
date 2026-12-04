package tui

import (
	"io"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

func newTest(t *testing.T, w, h int) *model {
	t.Helper()
	st, err := pages.Load("../../testdata/pages")
	if err != nil {
		t.Fatal(err)
	}
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.Ascii)
	m := New(Options{Store: func() *pages.Store { return st }, Lang: "en", Renderer: r, Version: "test"}).(*model)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func keys(m *model, ks ...string) {
	for _, k := range ks {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "down":
			msg = tea.KeyMsg{Type: tea.KeyDown}
		case "backspace":
			msg = tea.KeyMsg{Type: tea.KeyBackspace}
		case "ctrl+l":
			msg = tea.KeyMsg{Type: tea.KeyCtrlL}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		m.Update(msg)
	}
}

func typeText(m *model, s string) {
	for _, r := range s {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(searchMsg{}) // the debounced search
}

func checkSize(t *testing.T, m *model) {
	t.Helper()
	v := m.View()
	lines := strings.Split(v, "\n")
	if len(lines) != m.height {
		t.Errorf("view has %d lines, terminal has %d", len(lines), m.height)
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > m.width {
			t.Errorf("line %d is %d cells wide, terminal has %d: %q", i, w, m.width, l)
		}
	}
}

func TestSearchAndPreview(t *testing.T) {
	m := newTest(t, 120, 30)
	typeText(m, "tar")
	if m.selected() != "tar" {
		t.Fatalf("selected %q, results %v", m.selected(), m.results)
	}
	v := m.View()
	if !strings.Contains(v, "Archiving utility.") || !strings.Contains(v, "{{path/to/target.tar}}") {
		t.Errorf("preview missing:\n%s", v)
	}
	if !strings.Contains(v, "pages v0.0-test") {
		t.Errorf("status bar missing:\n%s", v)
	}
	checkSize(t, m)

	typeText(m, "zzzz")
	if !strings.Contains(m.View(), "No matches.") {
		t.Error("no-match message missing")
	}
	keys(m, "esc")
	if m.input.Value() != "" || len(m.results) == 0 {
		t.Error("Esc did not clear the search")
	}
}

func TestOpenPageAndBack(t *testing.T) {
	m := newTest(t, 100, 30)
	typeText(m, "tar")
	keys(m, "enter")
	if m.mode != modePage || m.page.Name != "tar" {
		t.Fatalf("mode %v", m.mode)
	}
	checkSize(t, m)
	// "See also" links: the tar fixture mentions gzip.
	if len(m.links) == 0 || m.links[0] != "gzip" || !strings.Contains(m.View(), "[1] gzip") {
		t.Fatalf("links %v\n%s", m.links, m.View())
	}
	keys(m, "1")
	if m.page.Name != "gzip" || len(m.history) != 1 {
		t.Fatalf("follow link: page %q history %v", m.page.Name, m.history)
	}
	keys(m, "esc")
	if m.page == nil || m.page.Name != "tar" {
		t.Fatal("Esc did not go back to tar")
	}
	keys(m, "esc")
	if m.mode != modeSearch || !m.input.Focused() {
		t.Fatal("Esc did not return to search")
	}
}

func TestPlatformAndLanguage(t *testing.T) {
	m := newTest(t, 100, 30)
	typeText(m, "tar")
	keys(m, "enter")
	keys(m, "ctrl+l")
	if m.mode != modeLang || len(m.langs) < 2 {
		t.Fatalf("picker: mode %v langs %v", m.mode, m.langs)
	}
	for m.langs[m.langPick] != "it" {
		keys(m, "down")
	}
	if !strings.Contains(m.View(), "> it") {
		t.Errorf("selected language not visible:\n%s", m.View())
	}
	keys(m, "enter")
	if m.mode != modePage || m.page.Lang != "it" || !strings.Contains(m.View(), "archiviazione") {
		t.Errorf("language not applied: %v %s", m.mode, m.page.Lang)
	}
	first := m.page.Platform
	keys(m, "tab")
	if m.page.Platform == first {
		t.Errorf("Tab did not change platform from %s", first)
	}
}

func TestKeysWhileTyping(t *testing.T) {
	m := newTest(t, 100, 30)
	typeText(m, "qr?")
	if m.input.Value() != "qr?" || m.mode != modeSearch {
		// q, r and ? are text while typing (? opens help on an empty box).
		t.Errorf("value %q mode %v", m.input.Value(), m.mode)
	}
	m = newTest(t, 100, 30)
	keys(m, "?")
	if m.mode != modeHelp || !strings.Contains(m.View(), "cycle platform") {
		t.Error("help not shown")
	}
	keys(m, "x")
	if m.mode != modeSearch {
		t.Error("help not closed")
	}
	keys(m, "esc", "r")
	if m.mode != modePage {
		t.Error("r did not open a random page")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	if cmd == nil {
		t.Error("q did not quit")
	}
}

func TestNarrowAndTiny(t *testing.T) {
	for _, size := range [][2]int{{60, 20}, {20, 5}, {200, 60}} {
		m := newTest(t, size[0], size[1])
		typeText(m, "ta")
		checkSize(t, m)
		keys(m, "enter")
		checkSize(t, m)
	}
}

func TestHostileContent(t *testing.T) {
	m := newTest(t, 100, 40)
	typeText(m, "evil")
	keys(m, "enter")
	v := m.View()
	if strings.ContainsAny(v, "\x1b\x07\u009b") {
		t.Errorf("control characters reached the screen: %q", v)
	}
	// Pasted escape sequences in the search box are not kept.
	m = newTest(t, 100, 40)
	typeText(m, "a\x1b[2Jb")
	if strings.ContainsRune(m.input.Value(), 0x1b) {
		t.Errorf("escape in search: %q", m.input.Value())
	}
}

// FuzzKeys presses arbitrary keys at arbitrary sizes: no panic, and the
// screen always fits the terminal.
func FuzzKeys(f *testing.F) {
	f.Add("tar\r1\x1b\x1b?x\t\x0c\x1b[B\r", 80, 24)
	f.Add("r\rG\x7f/qq", 20, 5)
	f.Fuzz(func(t *testing.T, input string, w, h int) {
		w, h = 20+abs(w)%180, 5+abs(h)%60
		m := newTest(t, w, h)
		for _, r := range input {
			var msg tea.KeyMsg
			switch r {
			case '\r':
				msg = tea.KeyMsg{Type: tea.KeyEnter}
			case 0x1b:
				msg = tea.KeyMsg{Type: tea.KeyEsc}
			case '\t':
				msg = tea.KeyMsg{Type: tea.KeyTab}
			case 0x0c:
				msg = tea.KeyMsg{Type: tea.KeyCtrlL}
			case 0x7f:
				msg = tea.KeyMsg{Type: tea.KeyBackspace}
			case 0x0e:
				msg = tea.KeyMsg{Type: tea.KeyDown}
			case 0x10:
				msg = tea.KeyMsg{Type: tea.KeyUp}
			default:
				msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
			}
			m.Update(msg)
		}
		m.Update(searchMsg{})
		checkSize(t, m)
	})
}

func abs(x int) int {
	if x < 0 {
		if x == -x {
			return 0
		}
		return -x
	}
	return x
}

func TestSearchIsDebounced(t *testing.T) {
	m := newTest(t, 100, 30)
	var cmds int
	for _, r := range "tarxyz" {
		if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}); cmd != nil {
			cmds++
		}
	}
	if m.lastQuery != "" {
		t.Errorf("searched before the delay: %q", m.lastQuery)
	}
	m.Update(searchMsg{})
	if m.lastQuery != "tarxyz" {
		t.Errorf("pending search not run: %q", m.lastQuery)
	}
}
