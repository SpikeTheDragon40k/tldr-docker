// Command tldr-server serves tldr pages over HTTP and SSH.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/config"
	"github.com/spikethedragon40k/tldr-docker/internal/httpserver"
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/render"
	"github.com/spikethedragon40k/tldr-docker/internal/sshserver"
	"github.com/spikethedragon40k/tldr-docker/internal/updater"
)

// version is set at build time with -ldflags "-X main.version=…".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))

	cfg, err := config.FromEnv(os.LookupEnv)
	if err != nil {
		fmt.Fprintln(stderr, "tldr-server: configuration error:", err)
		return 2
	}

	switch cmd {
	case "serve":
		return serve(cfg, log)
	case "healthcheck":
		return healthcheck(cfg, stderr)
	case "query":
		return query(cfg, args, stdout, stderr, log)
	case "update":
		return update(cfg, stdout, log)
	case "version":
		fmt.Fprintln(stdout, "tldr-server", version)
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, helpText)
		return 0
	default:
		fmt.Fprintf(stderr, "tldr-server: unknown command %q\n\n%s", cmd, helpText)
		return 2
	}
}

const helpText = `Usage: tldr-server [command]

Commands:
  serve                       run the server (default)
  healthcheck                 check that the local server answers (for HEALTHCHECK)
  query <cmd> [-p P] [-L L]   print a page to stdout
  update                      download the latest pages into the data directory
                              (a running server picks them up within a minute)
  version                     print the version

Configuration is read from TLDR_* environment variables; see the README.
`

// loadStore prefers pages in the data directory and falls back to the
// baked-in pages if they are missing or invalid.
func loadStore(cfg *config.Config, log *slog.Logger) (*pages.Store, error) {
	if p := cfg.DataPagesFile(); fileExists(p) {
		st, err := pages.Load(p)
		if err == nil {
			log.Info("loaded pages", "from", p, "version", st.Info().Version, "pages", st.PageCount())
			return st, nil
		}
		log.Error("ignoring invalid pages in data directory", "path", p, "err", err)
	}
	st, err := pages.Load(cfg.PagesFile)
	if err != nil {
		return nil, err
	}
	log.Info("loaded pages", "from", cfg.PagesFile, "version", st.Info().Version, "pages", st.PageCount())
	return st, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func serve(cfg *config.Config, log *slog.Logger) int {
	st, err := loadStore(cfg, log)
	if err != nil {
		log.Error("cannot load pages", "err", err)
		return 1
	}
	// Loading parses every page once; hand that garbage back to the OS.
	debug.FreeOSMemory()

	srv, err := httpserver.New(cfg, st, version, log)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	defer srv.Stop()

	var sshSrv *sshserver.Server
	var sshLn net.Listener
	if cfg.SSHPort != 0 {
		if sshSrv, err = newSSHServer(cfg, st, log); err != nil {
			log.Error("cannot start ssh", "err", err)
			return 1
		}
		if sshLn, err = net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(cfg.SSHPort))); err != nil {
			log.Error("cannot start ssh", "err", err)
			return 1
		}
	}

	var current atomic.Pointer[pages.Store]
	current.Store(st)
	runner := &updater.Runner{
		Source:   cfg.SourceURL,
		Interval: cfg.UpdateInterval,
		DataFile: cfg.DataPagesFile(),
		Client:   updateClient(),
		Log:      log,
		Current:  current.Load,
		Apply: func(st *pages.Store) {
			current.Store(st)
			srv.SetStore(st)
			if sshSrv != nil {
				sshSrv.SetStore(st)
			}
		},
	}
	srv.SetUpdateStatus(runner.Status)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hs := srv.HTTPServer(net.JoinHostPort("", strconv.Itoa(cfg.HTTPPort)))
	errc := make(chan error, 2)
	go func() { errc <- fmt.Errorf("http: %w", hs.ListenAndServe()) }()
	if sshSrv != nil {
		go func() {
			if err := sshSrv.Serve(sshLn); err != nil {
				errc <- fmt.Errorf("ssh: %w", err)
			}
		}()
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		runner.Run(runCtx)
	}()
	sshAddr := "disabled"
	if sshLn != nil {
		sshAddr = sshLn.Addr().String()
	}
	log.Info("tldr-server listening", "version", version, "http", hs.Addr, "ssh", sshAddr, "base_path", cfg.BasePath)

	code := 0
	select {
	case err := <-errc:
		log.Error("server failed", "err", err)
		code = 1
	case <-ctx.Done():
	}
	log.Info("shutting down")
	cancelRun()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("shutdown", "err", err)
		code = 1
	}
	if sshSrv != nil {
		sshSrv.Shutdown(shutdownCtx)
	}
	<-runDone
	return code
}

func newSSHServer(cfg *config.Config, st *pages.Store, log *slog.Logger) (*sshserver.Server, error) {
	hostKey, err := sshserver.LoadOrCreateHostKey(cfg.HostKeyFile(), log)
	if err != nil {
		return nil, err
	}
	var keys *sshserver.AuthorizedKeys
	if cfg.SSHAuth == config.SSHAuthKeys {
		if keys, err = sshserver.LoadAuthorizedKeys(cfg.AuthorizedKeysFile(), log); err != nil {
			return nil, fmt.Errorf("TLDR_SSH_AUTH=keys: %w", err)
		}
	}
	return sshserver.New(cfg, st, hostKey, keys, version, log), nil
}

// updateClient downloads pages, honoring HTTPS_PROXY and friends.
func updateClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Minute}
}

// update runs one refresh into the data directory.
func update(cfg *config.Config, stdout io.Writer, log *slog.Logger) int {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := loadStore(cfg, quiet)
	if err != nil {
		st = nil // no usable pages: any valid release will do
	}
	r := &updater.Runner{
		Source:      cfg.SourceURL,
		DataFile:    cfg.DataPagesFile(),
		Client:      updateClient(),
		Log:         log,
		Current:     func() *pages.Store { return st },
		MustPersist: true,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	nst, err := r.Update(ctx)
	switch {
	case errors.Is(err, updater.ErrUnchanged):
		fmt.Fprintf(stdout, "pages %s are up to date\n", st.Info().Version)
		return 0
	case err != nil:
		log.Error("update failed", "err", err)
		return 1
	}
	fmt.Fprintf(stdout, "updated pages to %s (%d pages) in %s\n", nst.Info().Version, nst.PageCount(), cfg.DataPagesFile())
	return 0
}

func healthcheck(cfg *config.Config, stderr io.Writer) int {
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil}, // never go through a proxy
	}
	url := fmt.Sprintf("http://127.0.0.1:%d%shealthz", cfg.HTTPPort, cfg.BasePath)
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintln(stderr, "unhealthy:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "unhealthy: status", resp.Status)
		return 1
	}
	return 0
}

func query(cfg *config.Config, args []string, stdout, stderr io.Writer, log *slog.Logger) int {
	fs := flag.NewFlagSet("query", flag.ContinueOnError)
	fs.SetOutput(stderr)
	platform := fs.String("p", cfg.Platform, "platform (common, linux, osx, windows, …)")
	lang := fs.String("L", cfg.Lang, "language (en, it, pt_BR, …)")
	color := fs.Bool("color", isTerminal(stdout) && os.Getenv("NO_COLOR") == "", "use ANSI colors")
	// Accept flags before or after the command name.
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fmt.Fprintln(stderr, "usage: tldr-server query <command> [-p platform] [-L language]")
		return 2
	}
	name := pages.NormalizeName(rest[0])
	if err := fs.Parse(rest[1:]); err != nil {
		return 2
	}
	if !pages.ValidLang(*lang) || (*platform != "" && !pages.ValidPlatform(*platform)) {
		fmt.Fprintln(stderr, "tldr-server: invalid language or platform")
		return 2
	}

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := loadStore(cfg, quiet)
	if err != nil {
		log.Error("cannot load pages", "err", err)
		return 1
	}
	res, ok := st.Resolve(name, *platform, *lang)
	if !ok {
		fmt.Fprintf(stderr, "tldr-server: no page for %q\n", name)
		return 1
	}
	if err := render.Text(stdout, res, *color); err != nil {
		return 1
	}
	return 0
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
