package tui

import (
	"context"
	"errors"
	"io"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Session is one running interface.
type Session struct {
	p *tea.Program
}

// Config describes the client terminal.
type Config struct {
	Term          string // TERM from the pty request
	Width, Height int
	Theme         string // "light", "dark" or "" (dark)
	NoColor       bool
}

// Start runs the interface on in/out until the user quits or ctx is done.
// out must accept the client's terminal output; in delivers its keys.
func Start(ctx context.Context, in io.Reader, out io.Writer, c Config, o Options) *Session {
	r := lipgloss.NewRenderer(out)
	profile := termenv.ANSI256
	switch {
	case c.NoColor || c.Term == "dumb" || c.Term == "":
		profile = termenv.Ascii
	case c.Term == "xterm-direct" || c.Term == "xterm-kitty" || c.Term == "alacritty" || c.Term == "wezterm":
		profile = termenv.TrueColor
	}
	r.SetColorProfile(profile)
	// Asking the terminal for its background would mix the answer into the
	// key input, so the theme is chosen by the client: dark unless asked.
	r.SetHasDarkBackground(c.Theme != "light")
	o.Renderer = r
	o.Color = profile != termenv.Ascii

	p := tea.NewProgram(New(o),
		tea.WithContext(ctx),
		tea.WithInput(in),
		tea.WithOutput(out),
		tea.WithAltScreen(),
		tea.WithoutSignalHandler(),
		tea.WithEnvironment([]string{"TERM=" + c.Term}),
	)
	s := &Session{p: p}
	go p.Send(tea.WindowSizeMsg{Width: c.Width, Height: c.Height})
	return s
}

// Resize tells the interface the terminal size changed.
func (s *Session) Resize(w, h int) { go s.p.Send(tea.WindowSizeMsg{Width: w, Height: h}) }

// Wait runs the program and returns when it ends. A cancelled context is
// a normal end.
func (s *Session) Wait() error {
	_, err := s.p.Run()
	if errors.Is(err, tea.ErrProgramKilled) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
