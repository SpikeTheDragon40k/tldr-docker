package sshserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/spikethedragon40k/tldr-docker/internal/config"
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestParseCommand(t *testing.T) {
	tests := []struct {
		in   string
		want request
	}{
		{"", request{action: actionInteractive}},
		{"--theme light -L it", request{action: actionInteractive, theme: "light", lang: "it"}},
		{"help", request{action: actionUsage}},
		{"--help", request{action: actionUsage}},
		{"tar", request{action: actionPage, name: "tar"}},
		{"  TAR  ", request{action: actionPage, name: "tar"}},
		{"git commit", request{action: actionPage, name: "git-commit"}},
		{"tar -p linux -L it", request{action: actionPage, name: "tar", platform: "linux", lang: "it"}},
		{"--platform=OSX --language=pt_BR open", request{action: actionPage, name: "open", platform: "osx", lang: "pt_BR"}},
		{"-- tar", request{action: actionPage, name: "tar"}},
		{"7z", request{action: actionPage, name: "7z"}},
		{"g++", request{action: actionPage, name: "g++"}},
		{"-s compress archive", request{action: actionSearch, name: "compress archive"}},
		{"--random -L it", request{action: actionRandom, lang: "it"}},
		{"-v", request{action: actionVersion}},
	}
	for _, tt := range tests {
		got, err := parseCommand(tt.in)
		if err != nil {
			t.Errorf("parseCommand(%q): %v", tt.in, err)
			continue
		}
		got.color = nil
		if *got != tt.want {
			t.Errorf("parseCommand(%q) = %+v, want %+v", tt.in, *got, tt.want)
		}
	}
	if r, _ := parseCommand("tar --no-color"); r.color == nil || *r.color {
		t.Error("--no-color ignored")
	}

	for _, bad := range []string{
		"tar; rm -rf /", "$(id)", "`id`", "tar|sh", "../etc/passwd", "tar\x1b[2J", "a\x00b",
		".hidden", "-x", "--platform", "-p ../x tar", "-L en/../x tar", "-s", "-r tar",
		"-v=1", "--help=x", "--theme blue", "tar -p", "-s -r x", "ü", "tar && ls",
		strings.Repeat("a", 65), strings.Repeat("a ", 40), strings.Repeat("x", maxCommandLen+1),
	} {
		if r, err := parseCommand(bad); err == nil {
			t.Errorf("parseCommand(%q) accepted: %+v", bad, *r)
		}
	}
}

// testServer starts a server on a random local port.
func testServer(t *testing.T, keys *AuthorizedKeys, opts ...func(*Server)) (addr string, srv *Server) {
	t.Helper()
	st, err := pages.Load("../../testdata/pages")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.FromEnv(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	host, err := LoadOrCreateHostKey(filepath.Join(t.TempDir(), "host_key"), quiet)
	if err != nil {
		t.Fatal(err)
	}
	srv = New(cfg, st, host, keys, "test", quiet)
	for _, o := range opts {
		o(srv)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return l.Addr().String(), srv
}

func dial(t *testing.T, addr string, auth ...ssh.AuthMethod) (*ssh.Client, error) {
	t.Helper()
	return ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "anyone",
		Auth:            auth,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
}

type result struct {
	stdout, stderr string
	code           int
}

func runCmd(t *testing.T, addr, cmd string, pty bool) result {
	t.Helper()
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sess, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if pty {
		if err := sess.RequestPty("xterm", 24, 80, ssh.TerminalModes{}); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	sess.Stdout, sess.Stderr = &out, &errOut
	err = sess.Run(cmd)
	code := 0
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitStatus()
	} else if err != nil {
		t.Fatalf("run %q: %v", cmd, err)
	}
	return result{out.String(), errOut.String(), code}
}

func TestLookup(t *testing.T) {
	addr, _ := testServer(t, nil)

	r := runCmd(t, addr, "tar", false)
	if r.code != 0 || !strings.Contains(r.stdout, "tar") || !strings.Contains(r.stdout, "\x1b[") {
		t.Errorf("tar: %+v", r)
	}
	r = runCmd(t, addr, "tar --no-color -p linux", false)
	if r.code != 0 || strings.Contains(r.stdout, "\x1b") || strings.Contains(r.stdout, "\r") {
		t.Errorf("tar --no-color: %+v", r)
	}
	r = runCmd(t, addr, "git commit --no-color", false)
	if r.code != 0 || !strings.Contains(r.stdout, "git commit") {
		t.Errorf("git commit: %+v", r)
	}
	r = runCmd(t, addr, "tar -L it --no-color", false)
	if r.code != 0 || !strings.Contains(r.stdout, "archiviazione") {
		t.Errorf("tar -L it: %+v", r)
	}
	r = runCmd(t, addr, "tarr", false)
	if r.code != 1 || !strings.Contains(r.stderr, `no page for "tarr"`) || !strings.Contains(r.stderr, "tar") {
		t.Errorf("missing page: %+v", r)
	}
	r = runCmd(t, addr, "tar; id", false)
	if r.code != 2 || !strings.Contains(r.stderr, "invalid command name") || r.stdout != "" {
		t.Errorf("injection attempt: %+v", r)
	}
	r = runCmd(t, addr, "tar -p beos", false)
	if r.code != 2 || !strings.Contains(r.stderr, "unknown platform") {
		t.Errorf("unknown platform: %+v", r)
	}
	r = runCmd(t, addr, "-s gz", false)
	if r.code != 0 || !strings.Contains(r.stdout, "gzip") {
		t.Errorf("search: %+v", r)
	}
	r = runCmd(t, addr, "-v", false)
	if r.code != 0 || !strings.Contains(r.stdout, "tldr-server test") || !strings.Contains(r.stdout, "v0.0-test") {
		t.Errorf("version: %+v", r)
	}
	r = runCmd(t, addr, "-r --no-color", false)
	if r.code != 0 || r.stdout == "" {
		t.Errorf("random: %+v", r)
	}
	r = runCmd(t, addr, "evil --no-color", false)
	if r.code != 0 || strings.ContainsAny(r.stdout, "\x1b\x07\u009b") {
		t.Errorf("control characters reached the client: %q", r.stdout)
	}
	// With a pty the client terminal is raw: lines must end in CRLF.
	r = runCmd(t, addr, "tar --no-color", true)
	if r.code != 0 || !strings.Contains(r.stdout, "\r\n") || strings.Contains(strings.ReplaceAll(r.stdout, "\r\n", ""), "\n") {
		t.Errorf("pty output: %q", r.stdout)
	}
}

func TestShellShowsUsage(t *testing.T) {
	addr, _ := testServer(t, nil)
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sess, _ := c.NewSession()
	var out bytes.Buffer
	sess.Stdout = &out
	if err := sess.Shell(); err != nil {
		t.Fatal(err)
	}
	if err := sess.Wait(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Usage: ssh -p 2222 <host> <command>") {
		t.Errorf("usage: %q", out.String())
	}
}

func TestRefusesEverythingElse(t *testing.T) {
	addr, _ := testServer(t, nil)
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// Port forwarding, both directions.
	if _, err := c.Listen("tcp", "127.0.0.1:0"); err == nil {
		t.Error("remote forwarding allowed")
	}
	if _, err := c.Dial("tcp", "127.0.0.1:22"); err == nil {
		t.Error("local forwarding allowed")
	}
	if ok, _, _ := c.SendRequest("keepalive@openssh.com", true, nil); ok {
		t.Error("global request accepted")
	}

	sess, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Setenv("LD_PRELOAD", "/x.so"); err == nil {
		t.Error("env accepted")
	}
	if err := sess.RequestSubsystem("sftp"); err == nil {
		t.Error("sftp subsystem accepted")
	}
	for _, typ := range []string{"x11-req", "auth-agent-req@openssh.com"} {
		if ok, _ := sess.SendRequest(typ, true, nil); ok {
			t.Errorf("%s accepted", typ)
		}
	}
	sess.Close()
}

func TestOneLookupPerConnection(t *testing.T) {
	addr, _ := testServer(t, nil)
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s1, _ := c.NewSession()
	if _, err := s1.Output("tar"); err != nil {
		t.Fatal(err)
	}
	if s2, err := c.NewSession(); err == nil {
		if _, err := s2.Output("tar"); err == nil {
			t.Error("second lookup on the same connection served")
		}
	}
}

func TestHandshakeTimeout(t *testing.T) {
	addr, _ := testServer(t, nil, func(s *Server) { s.timeout = 300 * time.Millisecond })
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Send nothing; the server must give up after handshakeTimeout.
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	_, err = io.Copy(io.Discard, conn)
	if err != nil {
		t.Fatalf("server kept an idle connection: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("closed after %v", d)
	}
}

func TestConnectionLimits(t *testing.T) {
	addr, srv := testServer(t, nil, func(s *Server) { s.maxPerIP = 4 })
	// Hold the per-address limit of connections open without handshaking.
	maxConnsPerIP := srv.maxPerIP
	var held []net.Conn
	for range maxConnsPerIP {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	waitFor(t, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return len(srv.conns) == maxConnsPerIP
	})
	if _, err := dial(t, addr); err == nil {
		t.Error("connection over the per-address limit accepted")
	}
	for _, c := range held {
		c.Close()
	}
	held = nil
	waitFor(t, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return len(srv.conns) == 0
	})
	if r := runCmd(t, addr, "tar", false); r.code != 0 {
		t.Errorf("not accepted after connections closed: %+v", r)
	}
}

func TestConnectionRate(t *testing.T) {
	addr, _ := testServer(t, nil)
	refused := false
	for range int(connBurst) + 5 {
		c, err := dial(t, addr)
		if err != nil {
			refused = true
			break
		}
		c.Close()
	}
	if !refused {
		t.Error("connection rate never limited")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newKey(t *testing.T) (ssh.Signer, string) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s, string(ssh.MarshalAuthorizedKey(s.PublicKey()))
}

func TestAuthorizedKeys(t *testing.T) {
	good, goodLine := newKey(t)
	bad, badLine := newKey(t)
	path := filepath.Join(t.TempDir(), "authorized_keys")
	os.WriteFile(path, []byte("# comment\n\n"+goodLine), 0o644)
	keys, err := LoadAuthorizedKeys(path, quiet)
	if err != nil {
		t.Fatal(err)
	}
	addr, _ := testServer(t, keys)

	if _, err := dial(t, addr); err == nil {
		t.Error("login without a key accepted")
	}
	if _, err := dial(t, addr, ssh.Password("x")); err == nil {
		t.Error("password login accepted")
	}
	if _, err := dial(t, addr, ssh.PublicKeys(bad)); err == nil {
		t.Error("unlisted key accepted")
	}
	c, err := dial(t, addr, ssh.PublicKeys(good))
	if err != nil {
		t.Fatalf("listed key refused: %v", err)
	}
	c.Close()

	// Swap the keys; the change is picked up without a restart.
	os.WriteFile(path, []byte(badLine), 0o644)
	future := time.Now().Add(time.Minute)
	os.Chtimes(path, future, future)
	keys.mu.Lock()
	keys.checked = time.Time{}
	keys.mu.Unlock()
	if _, err := dial(t, addr, ssh.PublicKeys(good)); err == nil {
		t.Error("revoked key accepted")
	}

	// A broken file denies everyone rather than keeping old keys.
	os.WriteFile(path, []byte("garbage\n"+goodLine), 0o644)
	os.Chtimes(path, future.Add(time.Minute), future.Add(time.Minute))
	keys.mu.Lock()
	keys.checked = time.Time{}
	keys.mu.Unlock()
	if _, err := dial(t, addr, ssh.PublicKeys(bad)); err == nil {
		t.Error("key accepted from an invalid file")
	}
}

func TestLoadAuthorizedKeysErrors(t *testing.T) {
	dir := t.TempDir()
	_, line := newKey(t)
	for name, content := range map[string]string{
		"empty":   "# nothing\n",
		"garbage": "not a key\n",
		"options": `from="10.0.0.0/8" ` + line,
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(content), 0o644)
		if _, err := LoadAuthorizedKeys(p, quiet); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := LoadAuthorizedKeys(filepath.Join(dir, "missing"), quiet); err == nil {
		t.Error("missing file accepted")
	}
}

func TestHostKeyPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host_key")
	a, err := LoadOrCreateHostKey(path, quiet)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("host key mode %v", fi.Mode().Perm())
	}
	b, err := LoadOrCreateHostKey(path, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.PublicKey().Marshal(), b.PublicKey().Marshal()) {
		t.Error("host key changed across loads")
	}
	if a.PublicKey().Type() != ssh.KeyAlgoED25519 {
		t.Errorf("host key type %s", a.PublicKey().Type())
	}

	// Unwritable directory: ephemeral key, no error.
	if _, err := LoadOrCreateHostKey(filepath.Join(t.TempDir(), "missing", "key"), quiet); err != nil {
		t.Errorf("ephemeral key: %v", err)
	}
	// Corrupt key: error, and the file is left alone.
	os.WriteFile(path, []byte("corrupt"), 0o600)
	if _, err := LoadOrCreateHostKey(path, quiet); err == nil {
		t.Error("corrupt host key accepted")
	}
	if data, _ := os.ReadFile(path); string(data) != "corrupt" {
		t.Error("corrupt host key overwritten")
	}
}

// interactiveSession opens a pty session with no command (the TUI).
func interactiveSession(t *testing.T, addr string, cmd string) (*ssh.Session, io.WriteCloser, *syncBuffer) {
	t.Helper()
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	sess, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.RequestPty("xterm-256color", 30, 110, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	out := &syncBuffer{}
	sess.Stdout = out
	in, err := sess.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if cmd == "" {
		err = sess.Shell()
	} else {
		err = sess.Start(cmd)
	}
	if err != nil {
		t.Fatal(err)
	}
	return sess, in, out
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestInteractive(t *testing.T) {
	addr, _ := testServer(t, nil)
	sess, in, out := interactiveSession(t, addr, "")
	waitFor(t, func() bool { return strings.Contains(out.String(), "pages v0.0-test") })
	io.WriteString(in, "gzip")
	waitFor(t, func() bool { return strings.Contains(out.String(), "Lempel-Ziv") })
	io.WriteString(in, "\r") // Enter: full page
	sess.WindowChange(20, 60)
	io.WriteString(in, "q")
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("q did not end the session")
	}
	if !strings.Contains(out.String(), "\x1b[?1049h") {
		t.Error("alternate screen not used")
	}

	// Options before the TUI: theme and language.
	sess, in, out = interactiveSession(t, addr, "--theme light -L it")
	waitFor(t, func() bool { return strings.Contains(out.String(), "· it ·") })
	in.Write([]byte{3}) // Ctrl+C
	if err := sess.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestInteractiveLimit(t *testing.T) {
	addr, srv := testServer(t, nil)
	srv.active.Store(maxInteractive)
	sess, _, _ := interactiveSession(t, addr, "")
	var exitErr *ssh.ExitError
	if err := sess.Wait(); !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Errorf("busy server: %v", err)
	}
}

func TestThrottledReaderBounded(t *testing.T) {
	pr, pw := io.Pipe()
	r := newThrottledReader(pr)
	go pw.Write(bytes.Repeat([]byte("x"), 1<<20))
	waitFor(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.buf) == inputBufferSize
	})
	time.Sleep(50 * time.Millisecond) // the rest of the megabyte is dropped
	r.mu.Lock()
	n := len(r.buf)
	r.mu.Unlock()
	if n != inputBufferSize {
		t.Fatalf("buffered %d bytes", n)
	}
	p := make([]byte, 1024)
	if n, err := r.Read(p); err != nil || n != inputChunk {
		t.Fatalf("read %d, %v", n, err)
	}
	pw.Close()
	for {
		if _, err := r.Read(p); err != nil {
			break
		}
	}
}
