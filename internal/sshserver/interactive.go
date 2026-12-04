package sshserver

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/spikethedragon40k/tldr-docker/internal/tui"
)

// Limits for interactive sessions, which last much longer than lookups.
const (
	maxInteractive  = 64               // concurrent interactive sessions in total
	interactiveIdle = 10 * time.Minute // no key pressed
	interactiveMax  = time.Hour        // absolute
	// Input is read at most 20 times a second, 256 bytes at a time. Keys that
	// arrive together become one update, so a paste or a flood costs a few
	// screen updates instead of one per byte.
	inputChunk         = 256
	inputPause         = 50 * time.Millisecond
	interactiveBusyMsg = "tldr: too many interactive sessions, try again later or run: ssh <host> <command>\r\n"
)

// interactive runs the terminal interface on a session with a pty.
func (s *Server) interactive(c net.Conn, start time.Time, ch ssh.Channel, reqs <-chan *ssh.Request, pty *ptyInfo, r *request) {
	if s.active.Add(1) > maxInteractive {
		s.active.Add(-1)
		io.WriteString(ch.Stderr(), interactiveBusyMsg)
		exit(ch, 1)
		return
	}
	defer s.active.Add(-1)

	c.SetDeadline(start.Add(interactiveMax))
	ctx, cancel := context.WithDeadline(context.Background(), start.Add(interactiveMax))
	defer cancel()
	go func() {
		select {
		case <-s.done: // server shutting down
			cancel()
		case <-ctx.Done():
		}
	}()

	lang, platform := s.cfg.Lang, s.cfg.Platform
	if r.lang != "" {
		lang = r.lang
	}
	if r.platform != "" && s.store.Load().HasPlatform(r.platform) {
		platform = r.platform
	}
	in := newThrottledReader(ch)
	sess := tui.Start(ctx, in, ch, tui.Config{
		Term:    pty.term,
		Width:   pty.width,
		Height:  pty.height,
		Theme:   r.theme,
		NoColor: r.color != nil && !*r.color,
	}, tui.Options{
		Store:    s.store.Load,
		Platform: platform,
		Lang:     lang,
		Version:  s.version,
		LangName: s.langName,
	})

	// Window changes and the idle timeout while the interface runs.
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case req, ok := <-reqs:
				if !ok {
					cancel()
					return
				}
				if req.Type == "window-change" {
					var w struct{ Cols, Rows, PxW, PxH uint32 }
					if ssh.Unmarshal(req.Payload, &w) == nil {
						sess.Resize(clampDim(w.Cols, 80), clampDim(w.Rows, 24))
					}
				}
				if req.WantReply {
					req.Reply(false, nil)
				}
			case <-t.C:
				if time.Since(time.Unix(0, in.last.Load())) > interactiveIdle {
					cancel()
					return
				}
			}
		}
	}()

	if err := sess.Wait(); err != nil {
		s.log.Warn("ssh interactive session ended with an error", "err", err)
	}
	exit(ch, 0)
}

func exit(ch ssh.Channel, code int) {
	status := make([]byte, 4)
	binary.BigEndian.PutUint32(status, uint32(code))
	ch.SendRequest("exit-status", false, status)
	ch.CloseWrite()
}

// inputBuffer holds at most this many unread bytes of client input; more
// is dropped. Without it, unread input waits in the SSH channel window,
// up to 2 MB per session.
const inputBufferSize = 4 << 10

// throttledReader drains client input as it arrives into a small buffer,
// dropping what does not fit, and hands it to the interface in chunks with
// a short pause, so a flood of input can neither keep the server busy nor
// fill its memory. It records the time of the last input for the idle
// timeout.
type throttledReader struct {
	last atomic.Int64

	mu   sync.Mutex
	cond *sync.Cond
	buf  []byte
	err  error
}

func newThrottledReader(r io.Reader) *throttledReader {
	t := &throttledReader{}
	t.cond = sync.NewCond(&t.mu)
	t.touch()
	go t.pump(r)
	return t
}

func (t *throttledReader) touch() { t.last.Store(time.Now().UnixNano()) }

func (t *throttledReader) pump(r io.Reader) {
	p := make([]byte, 32<<10)
	for {
		n, err := r.Read(p)
		t.mu.Lock()
		if n > 0 {
			t.touch()
			room := inputBufferSize - len(t.buf)
			t.buf = append(t.buf, p[:min(n, max(room, 0))]...)
		}
		if err != nil {
			t.err = err
		}
		t.cond.Broadcast()
		t.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (t *throttledReader) Read(p []byte) (int, error) {
	t.mu.Lock()
	for len(t.buf) == 0 && t.err == nil {
		t.cond.Wait()
	}
	if len(t.buf) == 0 {
		err := t.err
		t.mu.Unlock()
		return 0, err
	}
	n := copy(p[:min(len(p), inputChunk)], t.buf)
	t.buf = t.buf[n:]
	if len(t.buf) == 0 {
		t.buf = nil
	}
	t.mu.Unlock()
	time.Sleep(inputPause)
	return n, nil
}
