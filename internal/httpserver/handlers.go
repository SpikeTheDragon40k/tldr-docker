package httpserver

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/render"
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

func (s *Server) prefs(r *http.Request) request {
	q := r.URL.Query()
	p := request{lang: s.cfg.Lang, platform: s.cfg.Platform}
	if l := q.Get("lang"); pages.ValidLang(l) {
		p.lang, p.langSet = l, true
	}
	if pl := strings.ToLower(q.Get("platform")); pages.ValidPlatform(pl) {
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
		v := s.newView(r, st, s.prefs(r))
		s.html(w, http.StatusOK, "home", v)
		return
	}
	s.text(w, http.StatusOK, s.usage(r, st))
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r)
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
	v.Title = res.Page.Title
	v.Result = res
	v.HTMLLang = res.Lang
	v.RTL = rtlLangs[strings.SplitN(res.Lang, "_", 2)[0]]
	v.Notices = render.Notices(res)
	v.Source = render.SourceURL(res)
	v.Platforms = st.CommandPlatforms(res.Name)
	v.Translations = st.CommandLanguages(res.Name, res.Platform)
	s.html(w, http.StatusOK, "page", v)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request, st *pages.Store, p request, name string) {
	var suggestions []string
	if name != "" {
		suggestions = st.Search(name, suggestionsLimit)
	}
	if wantsHTML(r) {
		v := s.newView(r, st, p)
		v.Title = "Not found"
		v.Missing = name
		v.Results = s.items(st, suggestions, p.lang)
		s.html(w, http.StatusNotFound, "notfound", v)
		return
	}
	var b strings.Builder
	if name != "" {
		fmt.Fprintf(&b, "tldr: no page for %q.\n", name)
	} else {
		b.WriteString("tldr: invalid command name.\n")
	}
	if len(suggestions) > 0 {
		fmt.Fprintf(&b, "Did you mean: %s?\n", strings.Join(suggestions, ", "))
	}
	b.WriteString("Missing a page? Contribute it: https://github.com/tldr-pages/tldr/blob/main/CONTRIBUTING.md\n")
	s.text(w, http.StatusNotFound, b.String())
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r)
	q := r.URL.Query().Get("q")
	results := st.Search(q, searchLimit)
	if s.cfg.LogQueries {
		s.log.Info("search", "q", pages.Sanitize(q))
	}
	if wantsHTML(r) {
		v := s.newView(r, st, p)
		v.Title = "Search"
		v.Query = q
		v.Results = s.items(st, results, p.lang)
		s.html(w, http.StatusOK, "search", v)
		return
	}
	var b strings.Builder
	width := 0
	for _, n := range results {
		width = max(width, len(n))
	}
	for _, n := range results {
		fmt.Fprintf(&b, "%-*s  %s\n", width, n, st.Summary(n, p.lang))
	}
	if len(results) == 0 {
		b.WriteString("No matches.\n")
	}
	s.text(w, http.StatusOK, b.String())
}

func (s *Server) handleRandom(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r)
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
	Commands      int      `json:"commands"`
	Pages         int      `json:"pages"`
	Languages     []string `json:"languages"`
	Platforms     []string `json:"platforms"`
	ServerVersion string   `json:"server_version"`
}

type apiItem struct {
	Name      string   `json:"name"`
	Platforms []string `json:"platforms"`
	Summary   string   `json:"summary,omitempty"`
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
	})
}

func (s *Server) handleAPISearch(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r)
	q := r.URL.Query().Get("q")
	items := []apiItem{}
	for _, n := range st.Search(q, searchLimit) {
		items = append(items, apiItem{Name: n, Platforms: st.CommandPlatforms(n), Summary: st.Summary(n, p.lang)})
	}
	s.json(w, r, http.StatusOK, map[string]any{"query": q, "language": p.lang, "results": items})
}

func (s *Server) handleAPIPage(w http.ResponseWriter, r *http.Request) {
	st := s.store.Load()
	p := s.prefs(r)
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
	p := s.prefs(r)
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
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.Write(gz)
		return
	}
	w.Write(plain)
}

// --- helpers ---

func (s *Server) text(w http.ResponseWriter, status int, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Add("Vary", "Accept, User-Agent")
	w.WriteHeader(status)
	io.WriteString(w, body)
}

func (s *Server) html(w http.ResponseWriter, status int, name string, v *view) {
	var buf bytes.Buffer
	if err := s.tmpl[name].ExecuteTemplate(&buf, "base", v); err != nil {
		s.log.Error("render template", "template", name, "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Add("Vary", "Accept, User-Agent")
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

Pages %[2]s · %[3]d commands · %[4]d languages · pages are CC BY-SA 4.0
`, o, version, len(st.Names()), len(st.Languages()))
}

// --- HTML view model ---

type view struct {
	store *pages.Store

	Base, Title, HTMLLang, Query, LangParam, Origin string
	Info                                            pages.Info
	UpdatedAt                                       string
	Commands, Languages                             int
	ServerVersion                                   string

	Result       *pages.Result
	RTL          bool
	Notices      []string
	Source       string
	Platforms    []string
	Translations []string

	Results []apiItem
	Missing string
}

func (s *Server) newView(r *http.Request, st *pages.Store, p request) *view {
	v := &view{
		store:         st,
		Base:          s.cfg.BasePath,
		HTMLLang:      p.lang,
		Origin:        s.origin(r),
		Info:          st.Info(),
		Commands:      len(st.Names()),
		Languages:     len(st.Languages()),
		ServerVersion: s.version,
	}
	if p.langSet {
		v.LangParam = p.lang
	}
	if t := st.Info().UpdatedAt; !t.IsZero() {
		v.UpdatedAt = t.UTC().Format(time.DateOnly)
	}
	return v
}

// PageFor returns the page name for inline code if such a page exists.
func (v *view) PageFor(code string) string {
	n := pages.NormalizeName(code)
	if v.store.Has(n) {
		return n
	}
	return ""
}

// PageURL links to a page, keeping an explicitly chosen language.
func (v *view) PageURL(platform, name string) string {
	u := v.Base
	if platform != "" {
		u += url.PathEscape(platform) + "/"
	}
	u += url.PathEscape(name)
	if v.LangParam != "" {
		u += "?lang=" + url.QueryEscape(v.LangParam)
	}
	return u
}

// LangURL links to the current page in another language.
func (v *view) LangURL(lang string) string {
	return v.Base + url.PathEscape(v.Result.Platform) + "/" + url.PathEscape(v.Result.Name) + "?lang=" + url.QueryEscape(lang)
}

type spanCtx struct {
	Spans []pages.Inline
	Root  *view
}

// Spans bundles inline spans with the view for the "inline" template.
func (v *view) Spans(s []pages.Inline) spanCtx { return spanCtx{s, v} }
