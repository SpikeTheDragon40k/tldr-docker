// Package httpserver serves tldr pages over HTTP: colored text for terminal
// clients, server-rendered HTML for browsers, and a JSON API.
package httpserver

import (
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/config"
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/ratelimit"
	"github.com/spikethedragon40k/tldr-docker/internal/updater"
	"github.com/spikethedragon40k/tldr-docker/web"
)

// Search rate limit per client IP.
const (
	searchRate  = 5.0 // tokens per second
	searchBurst = 20.0
)

// Server is the HTTP frontend. Create it with New.
type Server struct {
	cfg     *config.Config
	version string
	log     *slog.Logger
	store   atomic.Pointer[pages.Store]
	tmpl    map[string]*template.Template
	cat     *web.Catalog
	static  fs.FS
	limiter *ratelimit.Limiter
	ips     clientIP
	apiIdx  atomic.Pointer[indexCache]
	handler http.Handler
	updates atomic.Pointer[func() updater.Status]
}

// New creates a server for the given store.
func New(cfg *config.Config, store *pages.Store, version string, log *slog.Logger) (*Server, error) {
	s := &Server{
		cfg:     cfg,
		version: version,
		log:     log,
		limiter: ratelimit.New(searchRate, searchBurst),
		ips:     clientIP{trusted: cfg.TrustedProxies},
	}
	s.SetStore(store)

	var err error
	if s.cat, err = web.LoadCatalog(); err != nil {
		return nil, err
	}
	if s.tmpl, err = parseTemplates(); err != nil {
		return nil, err
	}
	if s.static, err = fs.Sub(web.FS, "static"); err != nil {
		return nil, err
	}
	s.handler = s.routes()
	return s, nil
}

// SetStore atomically replaces the pages being served.
func (s *Server) SetStore(st *pages.Store) {
	s.store.Store(st)
	s.apiIdx.Store(&indexCache{})
}

// SetUpdateStatus makes /api/status report the state of the pages updater.
func (s *Server) SetUpdateStatus(f func() updater.Status) { s.updates.Store(&f) }

// Handler returns the root HTTP handler, including base path handling and
// security middleware.
func (s *Server) Handler() http.Handler { return s.handler }

// HTTPServer returns an http.Server with conservative limits and timeouts.
func (s *Server) HTTPServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           s.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
}

// Stop releases background resources.
func (s *Server) Stop() { s.limiter.Stop() }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /search", s.rateLimited(s.handleSearch))
	mux.HandleFunc("GET /random", s.handleRandom)
	mux.HandleFunc("GET /{cmd}", s.handlePage)
	mux.HandleFunc("GET /{platform}/{cmd}", s.handlePage)

	mux.HandleFunc("GET /api", s.handleAPIDocs)
	mux.HandleFunc("GET /api/status", s.handleAPIStatus)
	mux.HandleFunc("GET /api/index", s.handleAPIIndex)
	mux.HandleFunc("GET /api/search", s.rateLimited(s.handleAPISearch))
	mux.HandleFunc("GET /api/pages/{platform}/{cmd}", s.handleAPIPage)

	// Register each static file explicitly: a "/static/{file...}" wildcard
	// would conflict with "/{platform}/{cmd}".
	_ = fs.WalkDir(s.static, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			mux.HandleFunc("GET /static/"+p, s.handleStatic(p))
		}
		return nil
	})

	var h http.Handler = mux
	if base := s.cfg.BasePath; base != "/" {
		prefix := strings.TrimSuffix(base, "/")
		inner := http.StripPrefix(prefix, mux)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == prefix:
				http.Redirect(w, r, base, http.StatusMovedPermanently)
			case strings.HasPrefix(r.URL.Path, base):
				inner.ServeHTTP(w, r)
			default:
				http.NotFound(w, r)
			}
		})
	}
	return s.secure(h)
}

func parseTemplates() (map[string]*template.Template, error) {
	out := map[string]*template.Template{}
	for _, name := range []string{"home", "page", "search", "notfound", "api"} {
		t, err := template.New(name).ParseFS(web.FS, "templates/base.html", path.Join("templates", name+".html"))
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", name, err)
		}
		out[name] = t
	}
	return out, nil
}

func (s *Server) handleStatic(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(s.static, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ctype := "application/octet-stream"
		switch path.Ext(name) {
		case ".css":
			ctype = "text/css; charset=utf-8"
		case ".js":
			ctype = "text/javascript; charset=utf-8"
		case ".svg":
			ctype = "image/svg+xml"
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(data)
	}
}
