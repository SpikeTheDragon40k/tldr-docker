// Package sshserver answers tldr lookups over SSH: "ssh -p 2222 host tar"
// prints the page and exits. There is no shell, no forwarding, no SFTP and
// no environment passing; the only thing a client can do is ask for a page.
package sshserver

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/spikethedragon40k/tldr-docker/internal/config"
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/ratelimit"
	"github.com/spikethedragon40k/tldr-docker/internal/render"
	"github.com/spikethedragon40k/tldr-docker/web"
)

// Limits. One-shot lookups finish in milliseconds, so they are tight.
const (
	maxConns         = 256 // concurrent connections in total
	connRate         = 2.0 // new connections per second per address
	connBurst        = 20.0
	handshakeTimeout = 10 * time.Second
	sessionTimeout   = 30 * time.Second // absolute limit for a connection
	maxAuthTries     = 3
	searchLimit      = 50
	suggestionsLimit = 5
	serverVersion    = "SSH-2.0-tldr-server"
)

// Server is the SSH frontend. Create it with New.
type Server struct {
	cfg     *config.Config
	version string
	log     *slog.Logger
	store   atomic.Pointer[pages.Store]
	ssh     *ssh.ServerConfig
	limiter *ratelimit.Limiter
	now     func() time.Time
	timeout time.Duration // handshake timeout; a field so tests can shorten it

	mu       sync.Mutex
	conns    map[net.Conn]netip.Addr
	perIP    map[netip.Addr]int
	closed   bool
	maxPerIP int // concurrent connections per client address
	langName func(string) string
	done     chan struct{} // closed by Shutdown
	active   atomic.Int32  // interactive sessions
	wg       sync.WaitGroup
}

// New creates an SSH server. hostKey signs the server's identity; keys, if
// not nil, restricts access to those public keys.
func New(cfg *config.Config, st *pages.Store, hostKey ssh.Signer, keys *AuthorizedKeys, version string, log *slog.Logger) *Server {
	s := &Server{
		cfg:      cfg,
		version:  version,
		log:      log,
		limiter:  ratelimit.New(connRate, connBurst),
		now:      time.Now,
		timeout:  handshakeTimeout,
		conns:    map[net.Conn]netip.Addr{},
		perIP:    map[netip.Addr]int{},
		done:     make(chan struct{}),
		maxPerIP: cfg.SSHMaxPerIP,
		langName: func(l string) string { return l },
	}
	if cat, err := web.LoadCatalog(); err == nil {
		s.langName = cat.LanguageName
	}
	s.store.Store(st)
	s.ssh = &ssh.ServerConfig{
		ServerVersion: serverVersion,
		MaxAuthTries:  maxAuthTries,
	}
	if keys == nil {
		s.ssh.NoClientAuth = true
	} else {
		s.ssh.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if keys.Allowed(k) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("key not authorized")
		}
	}
	s.ssh.AddHostKey(hostKey)
	return s
}

// SetStore atomically replaces the pages being served.
func (s *Server) SetStore(st *pages.Store) { s.store.Store(st) }

// Serve accepts connections on l until Shutdown is called.
func (s *Server) Serve(l net.Listener) error {
	defer s.limiter.Stop()
	go func() {
		<-s.done
		l.Close()
	}()
	var delay time.Duration
	for {
		c, err := l.Accept()
		if err != nil {
			if s.isClosed() {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			// Out of file descriptors or similar: back off and retry.
			delay = min(max(2*delay, 5*time.Millisecond), time.Second)
			s.log.Warn("ssh accept failed", "err", err, "retry_in", delay)
			time.Sleep(delay)
			continue
		}
		delay = 0
		ip := remoteIP(c)
		if !s.admit(c, ip) {
			c.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer s.release(c, ip)
			s.handle(c, ip)
		}()
	}
}

func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// Shutdown stops accepting connections and waits for open ones to finish,
// closing them when ctx is done.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.mu.Lock()
		for c := range s.conns {
			c.Close()
		}
		s.mu.Unlock()
		<-done
		return ctx.Err()
	}
	return nil
}

func remoteIP(c net.Conn) netip.Addr {
	if ap, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil {
		return ap.Addr().Unmap()
	}
	return netip.Addr{}
}

// admit applies the connection rate and concurrency limits.
func (s *Server) admit(c net.Conn, ip netip.Addr) bool {
	if !s.limiter.Allow(ip) {
		s.log.Debug("ssh connection rate limited", "ip", ip)
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(s.conns) >= maxConns || s.perIP[ip] >= s.maxPerIP {
		return false
	}
	s.conns[c] = ip
	s.perIP[ip]++
	return true
}

func (s *Server) release(c net.Conn, ip netip.Addr) {
	c.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, c)
	if s.perIP[ip]--; s.perIP[ip] <= 0 {
		delete(s.perIP, ip)
	}
}

func (s *Server) handle(c net.Conn, ip netip.Addr) {
	start := s.now()
	c.SetDeadline(start.Add(s.timeout))
	conn, chans, reqs, err := ssh.NewServerConn(c, s.ssh)
	if err != nil {
		s.log.Debug("ssh handshake failed", "ip", ip, "err", err)
		return
	}
	defer conn.Close()
	c.SetDeadline(start.Add(sessionTimeout))

	// Global requests are port forwarding and keepalives: refuse them all.
	go ssh.DiscardRequests(reqs)

	served := false
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.Prohibited, "only sessions are allowed")
			continue
		}
		if served {
			nc.Reject(ssh.ResourceShortage, "one session per connection")
			continue
		}
		served = true
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		s.session(c, start, ch, creqs)
		go ssh.DiscardRequests(creqs)
		// One lookup per connection. Let the client close the connection
		// after reading the exit status, so it does not report an error;
		// the session deadline bounds how long that may take.
	}
}

// ptyInfo is what the client told us about its terminal.
type ptyInfo struct {
	term          string
	width, height int
}

// session handles the requests of one session channel until it has run a
// command or the interactive interface, then closes it.
func (s *Server) session(c net.Conn, start time.Time, ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	var pty *ptyInfo
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			var p struct {
				Term                 string
				Cols, Rows, PxW, PxH uint32
				Modes                string
			}
			if err := ssh.Unmarshal(req.Payload, &p); err != nil {
				req.Reply(false, nil)
				continue
			}
			pty = &ptyInfo{term: sanitizeTerm(p.Term), width: clampDim(p.Cols, 80), height: clampDim(p.Rows, 24)}
			req.Reply(true, nil)
		case "window-change":
			req.Reply(false, nil) // only meaningful once the interface runs
		case "exec", "shell":
			cmd := ""
			if req.Type == "exec" {
				var payload struct{ Command string }
				if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
					req.Reply(false, nil)
					return
				}
				cmd = payload.Command
			}
			req.Reply(true, nil)
			if pty != nil {
				if r, err := parseCommand(cmd); err == nil && r.action == actionInteractive {
					s.interactive(c, start, ch, reqs, pty, r)
					return
				}
			}
			s.run(ch, cmd, pty != nil)
			return
		default:
			// env, subsystem (sftp), x11-req, auth-agent-req, signal, …
			req.Reply(false, nil)
		}
	}
}

func clampDim(v uint32, def int) int {
	if v == 0 {
		return def
	}
	return int(min(v, 1000))
}

// sanitizeTerm keeps TERM to a plain name.
func sanitizeTerm(t string) string {
	if len(t) > 64 {
		return ""
	}
	for _, r := range t {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '+') {
			return ""
		}
	}
	return t
}

// run executes a command and sends its output and exit status.
func (s *Server) run(ch ssh.Channel, cmd string, pty bool) {
	var out, errOut bytes.Buffer
	code := s.execute(&out, &errOut, cmd)
	stdout, stderr := out.Bytes(), errOut.Bytes()
	if pty {
		// The client's terminal is in raw mode: lines need a carriage return.
		stdout, stderr = crlf(stdout), crlf(stderr)
	}
	ch.Write(stdout)
	ch.Stderr().Write(stderr)
	status := make([]byte, 4)
	binary.BigEndian.PutUint32(status, uint32(code))
	ch.SendRequest("exit-status", false, status)
	ch.CloseWrite()
}

func crlf(b []byte) []byte {
	return bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
}

// execute runs one lookup and returns the exit status.
func (s *Server) execute(stdout, stderr io.Writer, cmd string) int {
	st := s.store.Load()
	req, err := parseCommand(cmd)
	if err != nil {
		fmt.Fprintf(stderr, "tldr: %v\n\n", err)
		io.WriteString(stderr, usage(s.cfg))
		return 2
	}
	lang, platform := s.cfg.Lang, s.cfg.Platform
	if req.lang != "" {
		lang = req.lang
	}
	if req.platform != "" {
		if !st.HasPlatform(req.platform) {
			fmt.Fprintf(stderr, "tldr: unknown platform %q (have: %s)\n", req.platform, strings.Join(st.Platforms(), ", "))
			return 2
		}
		platform = req.platform
	}
	color := true
	if req.color != nil {
		color = *req.color
	}

	switch req.action {
	case actionUsage, actionInteractive:
		io.WriteString(stdout, usage(s.cfg))
		return 0
	case actionVersion:
		info := st.Info()
		fmt.Fprintf(stdout, "tldr-server %s\npages %s (%d pages, %d languages)", s.version, info.Version, st.PageCount(), len(st.Languages()))
		if !info.UpdatedAt.IsZero() {
			fmt.Fprintf(stdout, ", updated %s", info.UpdatedAt.UTC().Format(time.DateOnly))
		}
		io.WriteString(stdout, "\n")
		return 0
	case actionSearch:
		if s.cfg.LogQueries {
			s.log.Info("ssh search", "q", req.name)
		}
		render.List(stdout, st, st.Search(req.name, searchLimit), lang)
		return 0
	case actionRandom:
		req.name = st.Random()
	}

	res, ok := st.Resolve(req.name, platform, lang)
	if !ok {
		render.NotFound(stderr, req.name, st.Search(req.name, suggestionsLimit))
		return 1
	}
	if s.cfg.LogQueries {
		s.log.Info("ssh query", "cmd", res.Name, "platform", res.Platform, "lang", res.Lang)
	}
	render.Text(stdout, res, color)
	return 0
}

func usage(cfg *config.Config) string {
	port := ""
	if cfg.SSHPort != 22 {
		port = fmt.Sprintf("-p %d ", cfg.SSHPort)
	}
	return fmt.Sprintf(`tldr-server: simplified, community-driven man pages.

Usage: ssh %[1]s<host> <command> [options]
       ssh %[1]s<host>                     interactive browser (needs a terminal)

  ssh %[1]s<host> tar                 show the tar page
  ssh %[1]s<host> git commit          show git-commit
  ssh %[1]s<host> tar -p osx -L it    choose platform and language
  ssh %[1]s<host> -- -s archive       search
  ssh %[1]s<host> -- -r               random page
  ssh %[1]s<host> help                this help

Put -- before a leading option, or your ssh client takes it as its own.

Options:
  -p, --platform <name>   common, linux, osx, windows, android, …
  -L, --language <code>   en, it, de, pt_BR, …
  -s, --search            search instead of showing a page
  -r, --random            show a random page
  -v, --version           show server and pages versions
      --no-color          plain text without ANSI colors
      --theme <t>         light or dark colors for the interactive browser
                          (ssh -t %[1]s<host> -- --theme light)
  -h, --help              this help (ssh %[1]s<host> help)

Pages: %[2]s (CC BY-SA 4.0)
`, port, render.UpstreamRepo)
}
