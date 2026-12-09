package httpserver

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/render"
	"github.com/spikethedragon40k/tldr-docker/internal/updater"
)

const (
	searchLimit      = 50
	suggestionsLimit = 5
	cacheShort       = "public, max-age=300"
)

// rtlLangs are written right to left.
var rtlLangs = map[string]bool{"ar": true, "fa": true, "he": true}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]{1,255}$`)

// request holds the per-request lookup preferences.
type request struct {
	lang     string // requested language
	langSet  bool   // lang came from ?lang=
	platform string // preferred platform, "" for auto
}

// prefs reads lookup preferences from the query string. For HTML without an
// explicit ?lang=, the browser's Accept-Language picks the language.
func (s *Server) prefs(r *http.Request, html bool) request {
	st := s.store.Load()
	q := r.URL.Query()
	p := request{lang: s.cfg.Lang, platform: s.cfg.Platform}
	if l := q.Get("lang"); pages.ValidLang(l) {
		p.lang, p.langSet = l, true
	} else if html {
		if l := acceptLanguage(r.Header.Get("Accept-Language"), st.HasLang); l != "" {
			p.lang = l
		}
	}
	if pl := strings.ToLower(q.Get("platform")); pages.ValidPlatform(pl) && st.HasPlatform(pl) {
		p.platform = pl
	}
	return p
}

// commandName validates a command from the URL.
func commandName(raw string) (string, bool) {
	n := pages.NormalizeName(raw)
	if n == "" || len(n) > 64 || !utf8.ValidString(n) || pages.Sanitize(n) != n {
		return "", false
	}
	return n, true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, "ok\n")
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	if wantsHTML(r) {
		v := s.newView(r, st, s.prefs(r, true))
		v.Title = ""
		s.html(w, http.StatusOK, "home", v)
		return
	}
	s.text(w, http.StatusOK, s.usage(r, st))
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r, wantsHTML(r))
	if pl := r.PathValue("platform"); pl != "" {
		pl = strings.ToLower(pl)
		if !st.HasPlatform(pl) {
			s.notFound(w, r, st, p, r.PathValue("platform")+"/"+r.PathValue("cmd"))
			return
		}
		p.platform = pl
	}
	name, ok := commandName(r.PathValue("cmd"))
	if !ok {
		s.notFound(w, r, st, p, "")
		return
	}
	res, ok := st.Resolve(name, p.platform, p.lang)
	if !ok {
		s.notFound(w, r, st, p, name)
		return
	}
	if s.cfg.LogQueries {
		s.log.Info("query", "cmd", name, "platform", res.Platform, "lang", res.Lang)
	}
	s.servePage(w, r, st, p, res)
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request, st *pages.Store, p request, res *pages.Result) {
	w.Header().Set("Cache-Control", cacheShort)
	if !wantsHTML(r) {
		var buf bytes.Buffer
		render.Text(&buf, res, wantsColor(r))
		s.text(w, http.StatusOK, buf.String())
		return
	}
	v := s.newView(r, st, p)
	v.setResult(res)
	s.html(w, http.StatusOK, "page", v)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, st *pages.Store, p request, name string) {
	var suggestions []string
	if name != "" {
		suggestions = st.Search(name, suggestionsLimit)
	}
	if wantsHTML(r) {
		v := s.newView(r, st, p)
		v.Title = v.T("not_found_title")
		v.Missing = name
		v.Results = s.items(st, suggestions, p.lang)
		s.html(w, http.StatusNotFound, "notfound", v)
		return
	}
	var b strings.Builder
	render.NotFound(&b, name, suggestions)
	s.text(w, http.StatusNotFound, b.String())
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r, wantsHTML(r))
	q := r.URL.Query().Get("q")
	results := st.Search(q, searchLimit)
	if s.cfg.LogQueries {
		s.log.Info("search", "q", pages.Sanitize(q))
	}
	if wantsHTML(r) {
		v := s.newView(r, st, p)
		v.Title = v.T("search_title")
		v.Query = q
		v.Results = s.items(st, results, p.lang)
		s.html(w, http.StatusOK, "search", v)
		return
	}
	var b strings.Builder
	render.List(&b, st, results, p.lang)
	s.text(w, http.StatusOK, b.String())
}

func (s *Server) handleRandom(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r, wantsHTML(r))
	name := st.Random()
	w.Header().Set("Cache-Control", "no-store")
	if wantsHTML(r) {
		v := s.newView(r, st, p)
		http.Redirect(w, r, v.PageURL("", name), http.StatusFound)
		return
	}
	res, ok := st.Resolve(name, p.platform, p.lang)
	if !ok {
		http.Error(w, "no pages", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	render.Text(&buf, res, wantsColor(r))
	s.text(w, http.StatusOK, buf.String())
}

// --- JSON API ---

type apiStatus struct {
	pages.Info
	Commands      int             `json:"commands"`
	Pages         int             `json:"pages"`
	Languages     []string        `json:"languages"`
	Platforms     []string        `json:"platforms"`
	ServerVersion string          `json:"server_version"`
	Update        *updater.Status `json:"update,omitempty"`
}

type apiItem struct {
	Name      string   `json:"name"`
	Platforms []string `json:"platforms"`
	Summary   string   `json:"summary,omitempty"`
}

func (s *Server) handleAPIDocs(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	if wantsHTML(r) {
		v := s.newView(r, st, s.prefs(r, true))
		v.Title = v.T("api_title")
		s.html(w, http.StatusOK, "api", v)
		return
	}
	o := s.origin(r)
	s.text(w, http.StatusOK, fmt.Sprintf(`tldr-server JSON API (read-only, no authentication)

  GET %[1]sapi/status                          pages version, update date, counts
  GET %[1]sapi/pages/<platform>/<cmd>?lang=it  one page
  GET %[1]sapi/search?q=<query>&lang=it        search results
  GET %[1]sapi/index?lang=it                   all commands (for client-side search)
  GET %[1]shealthz                             health check
`, o))
}

func (s *Server) handleAPIStatus(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	w.Header().Set("Cache-Control", "no-store")
	s.json(w, r, http.StatusOK, apiStatus{
		Info:          st.Info(),
		Commands:      len(st.Names()),
		Pages:         st.PageCount(),
		Languages:     st.Languages(),
		Platforms:     st.Platforms(),
		ServerVersion: s.version,
		Update:        s.updateStatus(),
	})
}

func (s *Server) updateStatus() *updater.Status {
	f := s.updates.Load()
	if f == nil {
		return nil
	}
	st := (*f)()
	return &st
}

func (s *Server) handleAPISearch(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r, false)
	q := r.URL.Query().Get("q")
	items := []apiItem{}
	for _, n := range st.Search(q, searchLimit) {
		items = append(items, apiItem{Name: n, Platforms: st.CommandPlatforms(n), Summary: st.Summary(n, p.lang)})
	}
	s.json(w, r, http.StatusOK, map[string]any{"query": q, "language": p.lang, "results": items})
}

func (s *Server) handleAPIPage(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r, false)
	platform := strings.ToLower(r.PathValue("platform"))
	name, ok := commandName(r.PathValue("cmd"))
	if !ok || !st.HasPlatform(platform) {
		s.jsonError(w, r, http.StatusNotFound, "not found")
		return
	}
	res, ok := st.Resolve(name, platform, p.lang)
	if !ok {
		s.jsonError(w, r, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Cache-Control", cacheShort)
	s.json(w, r, http.StatusOK, render.JSON(res))
}

// indexCache holds the encoded /api/index per language for the current store.
type indexCache struct {
	mu    sync.Mutex
	plain map[string][]byte
	gz    map[string][]byte
}

func (s *Server) handleAPIIndex(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r, false)
	lang := p.lang
	if !st.HasLang(lang) {
		lang = pages.DefaultLang
	}
	c := s.apiIdx.Load()
	c.mu.Lock()
	if c.plain == nil {
		c.plain, c.gz = map[string][]byte{}, map[string][]byte{}
	}
	plain, gz := c.plain[lang], c.gz[lang]
	if plain == nil {
		items := make([]apiItem, 0, len(st.Names()))
		for _, n := range st.Names() {
			items = append(items, apiItem{Name: n, Platforms: st.CommandPlatforms(n), Summary: st.Summary(n, lang)})
		}
		plain, _ = json.Marshal(map[string]any{"language": lang, "version": st.Info().Version, "commands": items})
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Write(plain)
		zw.Close()
		gz = buf.Bytes()
		c.plain[lang], c.gz[lang] = plain, gz
	}
	c.mu.Unlock()

	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", cacheShort)
	h.Add("Vary", "Accept-Encoding")
	// The index only changes with the pages: let browsers revalidate cheaply.
	info := st.Info()
	etag := fmt.Sprintf(`"%x-%s"`, info.UpdatedAt.Unix(), lang)
	if info.SHA256 != "" {
		etag = fmt.Sprintf(`"%.16s-%s"`, info.SHA256, lang)
	}
	h.Set("ETag", etag)
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.Write(gz)
		return
	}
	w.Write(plain)
}

// --- helpers ---

// etagMatch reports whether an If-None-Match header matches etag, using weak
// comparison (RFC 9110): proxies that compress responses turn "x" into W/"x",
// and a client may send several tags.
func etagMatch(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

func (s *Server) text(w http.ResponseWriter, status int, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Add("Vary", "Accept, User-Agent")
	w.WriteHeader(status)
	io.WriteString(w, body)
}

func (s *Server) html(w http.ResponseWriter, status int, name string, v *view) {
	v.buildControls()
	var buf bytes.Buffer
	if err := s.tmpl[name].ExecuteTemplate(&buf, "base", v); err != nil {
		s.log.Error("render template", "template", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Add("Vary", "Accept, Accept-Language, User-Agent")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func (s *Server) json(w http.ResponseWriter, r *http.Request, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		s.log.Error("encode json", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(data)
	io.WriteString(w, "\n")
}

func (s *Server) jsonError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	s.json(w, r, status, map[string]string{"error": msg})
}

func (s *Server) items(st *pages.Store, names []string, lang string) []apiItem {
	out := make([]apiItem, 0, len(names))
	for _, n := range names {
		out = append(out, apiItem{Name: n, Summary: st.Summary(n, lang)})
	}
	return out
}

// origin is what users type before a page name in curl examples.
func (s *Server) origin(r *http.Request) string {
	host := r.Host
	if !hostRe.MatchString(host) {
		host = fmt.Sprintf("localhost:%d", s.cfg.HTTPPort)
	}
	return host + s.cfg.BasePath
}

func (s *Server) usage(r *http.Request, st *pages.Store) string {
	o := s.origin(r)
	info := st.Info()
	version := info.Version
	if version == "" {
		version = "unknown"
	}
	sshHint := ""
	if s.cfg.SSHPort != 0 {
		sshHint = fmt.Sprintf("SSH:      ssh -p %d <host> tar\n", s.cfg.SSHPort)
	}
	return fmt.Sprintf(`tldr-server: simplified man pages from tldr-pages

Usage:
  curl %[1]star                  page for tar (best platform)
  curl %[1]slinux/tar            page for a specific platform
  curl %[1]star?lang=it          page in another language
  curl %[1]ssearch?q=archive     search commands
  curl %[1]srandom               a random page

Options (query string):
  lang=<code>   language (en, it, pt_BR, ...)
  platform=<p>  preferred platform (common, linux, osx, windows, ...)
  nocolor       plain text without ANSI colors
  plain / html  force text or HTML output

JSON API: %[1]sapi/status, %[1]sapi/search?q=, %[1]sapi/pages/<platform>/<cmd>
%[5]s
Pages %[2]s · %[3]d commands · %[4]d languages · pages are CC BY-SA 4.0
`, o, version, len(st.Names()), len(st.Languages()), sshHint)
}
