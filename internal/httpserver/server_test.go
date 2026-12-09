package httpserver

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"testing"

	"github.com/spikethedragon40k/tldr-docker/internal/config"
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/updater"
)

func newServer(t *testing.T, env map[string]string) *Server {
	t.Helper()
	cfg, err := config.FromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	st, err := pages.Load("../../testdata/pages")
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(cfg, st, "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s
}

type resp struct {
	code   int
	header http.Header
	body   string
}

func get(t *testing.T, s *Server, target string, headers ...string) resp {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = "192.0.2.1:1234"
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return resp{rec.Code, rec.Header(), rec.Body.String()}
}

const browser = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

func TestContentNegotiation(t *testing.T) {
	s := newServer(t, nil)
	tests := []struct {
		name, target string
		headers      []string
		wantHTML     bool
		wantANSI     bool
	}{
		{"curl", "/tar", []string{"User-Agent", "curl/8.10.0", "Accept", "*/*"}, false, true},
		{"wget", "/tar", []string{"User-Agent", "Wget/1.24.5"}, false, true},
		{"browser", "/tar", []string{"User-Agent", "Mozilla/5.0", "Accept", browser}, true, false},
		{"script", "/tar", []string{"User-Agent", "python-requests/2.32"}, false, false},
		{"accept text", "/tar", []string{"User-Agent", "curl/8", "Accept", "text/plain"}, false, true},
		{"nocolor", "/tar?nocolor", []string{"User-Agent", "curl/8"}, false, false},
		{"force color", "/tar?color", nil, false, true},
		{"force plain", "/tar?plain", []string{"Accept", browser}, false, false},
		{"force html", "/tar?html", []string{"User-Agent", "curl/8"}, true, false},
	}
	for _, tt := range tests {
		r := get(t, s, tt.target, tt.headers...)
		if r.code != 200 {
			t.Errorf("%s: status %d", tt.name, r.code)
			continue
		}
		isHTML := strings.HasPrefix(r.header.Get("Content-Type"), "text/html")
		if isHTML != tt.wantHTML {
			t.Errorf("%s: html = %v", tt.name, isHTML)
		}
		if hasANSI := strings.Contains(r.body, "\x1b["); hasANSI != tt.wantANSI {
			t.Errorf("%s: ansi = %v", tt.name, hasANSI)
		}
		if !strings.Contains(r.header.Get("Vary"), "Accept") {
			t.Errorf("%s: missing Vary", tt.name)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	s := newServer(t, nil)
	for _, target := range []string{"/", "/tar", "/nope", "/api/status", "/static/style.css"} {
		r := get(t, s, target, "Accept", browser)
		h := r.header
		if c := h.Get("Content-Security-Policy"); !strings.Contains(c, "frame-ancestors 'none'") ||
			!strings.Contains(c, "script-src 'self'") || strings.Contains(c, "unsafe") {
			t.Errorf("%s: CSP = %q", target, h.Get("Content-Security-Policy"))
		}
		for k, v := range map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Referrer-Policy":        "no-referrer",
			"X-Frame-Options":        "DENY",
		} {
			if h.Get(k) != v {
				t.Errorf("%s: %s = %q", target, k, h.Get(k))
			}
		}
		if h.Get("Permissions-Policy") == "" {
			t.Errorf("%s: no Permissions-Policy", target)
		}
		if h.Get("Set-Cookie") != "" {
			t.Errorf("%s: sets a cookie", target)
		}
	}
}

var scriptTag = regexp.MustCompile(`<script[^>]*>`)

func TestHTMLNoInlineCode(t *testing.T) {
	s := newServer(t, nil)
	for _, target := range []string{"/", "/tar", "/search?q=ta", "/missing", "/api", "/evil"} {
		r := get(t, s, target, "Accept", browser)
		for _, tag := range scriptTag.FindAllString(r.body, -1) {
			if !strings.Contains(tag, ` src="`) && tag != `<script type="application/json" id="tldr-strings">` {
				t.Errorf("%s: inline script %q", target, tag)
			}
		}
		lower := strings.ToLower(r.body)
		for _, bad := range []string{"<style", " style=", " onclick=", " onload=", `href="javascript:`} {
			if strings.Contains(lower, bad) {
				t.Errorf("%s: HTML contains %q", target, bad)
			}
		}
	}
}

func TestHTMLEscapesPageContent(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/evil", "Accept", browser)
	if r.code != 200 {
		t.Fatalf("status %d", r.code)
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;img src=x onerror=alert(1)&gt;", "&lt;b&gt;file&lt;/b&gt;"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("missing escaped %q", want)
		}
	}
	for _, bad := range []string{"<script>alert", "<img", "<b>", "\x1b"} {
		if strings.Contains(r.body, bad) {
			t.Errorf("unescaped %q in HTML", bad)
		}
	}
	if strings.Contains(r.body, `href="javascript`) || strings.Contains(r.body, "onmouseover=\"x") {
		t.Error("unsafe link rendered")
	}
}

func TestPageHTML(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/tar?lang=it", "Accept", browser)
	for _, want := range []string{
		`<html lang="it" data-base="/" data-lang="it" data-lang-set>`,
		`<h1>tar</h1>`,
		`<a href="/gzip?lang=it"><code>gzip</code></a>`,
		`<span class="ph" data-ph="percorso/del/file.tar">percorso/del/file.tar</span>`,
		`<input type="text" data-ph="percorso/del/file.tar"`,
		`<a class="badge" href="/linux/tar?lang=it">linux</a>`,
		`<a class="badge" lang="en" href="/common/tar?lang=en">English</a>`,
		`<strong class="badge current" lang="it">Italiano</strong>`,
		`https://github.com/tldr-pages/tldr/blob/main/pages.it/common/tar.md`,
		`<input type="hidden" name="lang" value="it">`,
		`pagine v0.0-test · aggiornate il 2026-01-02`,
		`Modifica su GitHub`,
		`<option value="it" selected>Italiano</option>`,
		`<option value="common" selected>common</option>`,
		`<form class="pref" action="/tar" method="get">`,
		`"copied":"Copiato"`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("page HTML missing %q", want)
		}
	}
	r = get(t, s, "/gzip?lang=ar", "Accept", browser)
	if !strings.Contains(r.body, `<article class="page" lang="ar" dir="rtl"`) {
		t.Error("RTL page without dir=rtl")
	}
	// No UI strings for Arabic: the interface falls back to English.
	if !strings.Contains(r.body, `<html lang="en"`) || !strings.Contains(r.body, "Edit on GitHub") {
		t.Error("UI did not fall back to English")
	}
}

func TestLanguageFromBrowser(t *testing.T) {
	s := newServer(t, nil)
	tests := []struct{ header, wantLang, wantUI string }{
		{"it-IT,it;q=0.9,en;q=0.8", "it", "it"},
		{"pt-BR,pt;q=0.9", "pt_BR", "en"},
		{"de-DE,de;q=0.9,it;q=0.5", "it", "it"},
		{"", "en", "en"},
	}
	for _, tt := range tests {
		r := get(t, s, "/tar", "Accept", browser, "Accept-Language", tt.header)
		if !strings.Contains(r.body, `data-lang="`+tt.wantLang+`"`) || !strings.Contains(r.body, `<html lang="`+tt.wantUI+`"`) {
			t.Errorf("Accept-Language %q: want lang %s, ui %s", tt.header, tt.wantLang, tt.wantUI)
		}
		if strings.Contains(r.body, "data-lang-set") {
			t.Errorf("Accept-Language %q: language marked as explicitly chosen", tt.header)
		}
		if !strings.Contains(r.header.Get("Vary"), "Accept-Language") {
			t.Error("missing Vary: Accept-Language")
		}
	}
	// ?lang= wins, and terminal clients ignore Accept-Language.
	r := get(t, s, "/tar?lang=en", "Accept", browser, "Accept-Language", "it")
	if !strings.Contains(r.body, `data-lang="en"`) {
		t.Error("?lang= did not override Accept-Language")
	}
	r = get(t, s, "/tar", "User-Agent", "curl/8", "Accept-Language", "it")
	if !strings.Contains(r.body, "Archiving utility.") {
		t.Error("text output followed Accept-Language")
	}
}

func TestAcceptLanguage(t *testing.T) {
	has := func(l string) bool {
		switch l {
		case "en", "it", "pt_BR", "zh", "zh_TW", "no":
			return true
		}
		return false
	}
	for header, want := range map[string]string{
		"it":                                     "it",
		"en;q=0.1, it;q=0.9":                     "it",
		"pt":                                     "pt_BR",
		"zh-Hant-TW":                             "zh_TW",
		"zh-HK":                                  "zh_TW",
		"zh-CN":                                  "zh",
		"nb-NO":                                  "no",
		"fr-FR, de":                              "",
		"*":                                      "",
		"it;q=0":                                 "",
		"x" + strings.Repeat(",x", 1000) + ",it": "",
	} {
		if got := acceptLanguage(header, has); got != want {
			t.Errorf("acceptLanguage(%.30q) = %q, want %q", header, got, want)
		}
	}
}

func TestThemeParam(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/tar?theme=dark", "Accept", browser)
	if !strings.Contains(r.body, `data-theme="dark" data-theme-forced`) {
		t.Error("?theme=dark not applied server-side")
	}
	if !strings.Contains(r.body, `href="/tar?theme=light" data-theme-set="light"`) {
		t.Error("theme links do not work without JavaScript")
	}
	if !strings.Contains(r.body, `data-theme-set="dark" title="Dark" aria-pressed="true"`) {
		t.Error("current theme not pressed")
	}
	r = get(t, s, "/tar?theme=%22evil", "Accept", browser)
	if strings.Contains(r.body, "data-theme=") {
		t.Error("invalid theme reflected")
	}
}

func TestControlsKeepState(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/search?q=ta&lang=it&platform=linux", "Accept", browser)
	for _, want := range []string{
		`<form class="pref" action="/search" method="get">`,
		`<input type="hidden" name="q" value="ta">`,
		`<input type="hidden" name="platform" value="linux">`,
		`<option value="linux" selected>linux</option>`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("missing %q", want)
		}
	}
	s = newServer(t, map[string]string{"TLDR_BASE_PATH": "/docs"})
	r = get(t, s, "/docs/linux/tar", "Accept", browser)
	if !strings.Contains(r.body, `<form class="pref" action="/docs/tar" method="get">`) ||
		!strings.Contains(r.body, `<form class="pref" action="/docs/linux/tar" method="get">`) {
		t.Error("control forms ignore the base path")
	}
}

func TestAPIDocs(t *testing.T) {
	s := newServer(t, nil)
	if r := get(t, s, "/api", "Accept", browser); r.code != 200 || !strings.Contains(r.body, "api/pages/{platform}/{cmd}") {
		t.Errorf("api docs html: %d", r.code)
	}
	if r := get(t, s, "/api", "User-Agent", "curl/8"); r.code != 200 || !strings.Contains(r.body, "GET ") {
		t.Errorf("api docs text: %d", r.code)
	}
}

func TestNotices(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/tar?lang=de", "User-Agent", "curl/8")
	if !strings.Contains(r.body, `not available in "de"`) {
		t.Errorf("no language fallback notice: %s", r.body)
	}
	r = get(t, s, "/osx/apt", "Accept", browser)
	if !strings.Contains(r.body, `class="notice"`) {
		t.Error("no platform fallback notice")
	}
	r = get(t, s, "/linux/gzip", "User-Agent", "curl/8")
	if strings.Contains(r.body, "showing the") {
		t.Error("notice for an expected common fallback")
	}
}

func TestRoutes(t *testing.T) {
	s := newServer(t, nil)
	tests := []struct {
		target string
		code   int
		body   string
	}{
		{"/", 200, "Usage:"},
		{"/healthz", 200, "ok"},
		{"/tar", 200, "Archiving utility."},
		{"/TAR", 200, "Archiving utility."},
		{"/git%20commit", 200, "Commit files"},
		{"/linux/tar", 200, "GNU tar on Linux"},
		{"/common/tar", 200, "Archiving utility."},
		{"/apt", 200, "Package management"},
		{"/tar?platform=linux", 200, "GNU tar on Linux"},
		{"/missing", 404, "no page for \"missing\""},
		{"/tr", 404, "Did you mean: tar"},
		{"/nope/tar", 404, ""},
		{"/" + strings.Repeat("a", 65), 404, "invalid command"},
		{"/search?q=gz", 200, "gzip"},
		{"/search?q=zzzz", 200, "No matches."},
		{"/random", 200, ""},
		{"/static/style.css", 200, ":root"},
		{"/static/missing.css", 404, ""},
		{"/a/b/c", 404, ""},
	}
	for _, tt := range tests {
		r := get(t, s, tt.target, "User-Agent", "curl/8")
		if r.code != tt.code || !strings.Contains(r.body, tt.body) {
			t.Errorf("GET %s = %d %q, want %d containing %q", tt.target, r.code, r.body, tt.code, tt.body)
		}
	}
}

func TestRandomRedirectsBrowsers(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/random", "Accept", browser)
	if r.code != http.StatusFound || !strings.HasPrefix(r.header.Get("Location"), "/") {
		t.Errorf("random: %d %q", r.code, r.header.Get("Location"))
	}
}

func TestMethodsAndBodies(t *testing.T) {
	s := newServer(t, nil)
	req := httptest.NewRequest(http.MethodPost, "/tar", strings.NewReader("x=1"))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code < 400 {
		t.Errorf("POST accepted: %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodHead, "/tar", nil)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("HEAD: %d", rec.Code)
	}
	r := get(t, s, "/search?q="+strings.Repeat("a", 2000))
	if r.code != http.StatusRequestURITooLong {
		t.Errorf("long query: %d", r.code)
	}
}

func TestAPI(t *testing.T) {
	s := newServer(t, nil)

	r := get(t, s, "/api/status")
	var status struct {
		Version       string   `json:"version"`
		Commands      int      `json:"commands"`
		Pages         int      `json:"pages"`
		Languages     []string `json:"languages"`
		ServerVersion string   `json:"server_version"`
	}
	if err := json.Unmarshal([]byte(r.body), &status); err != nil {
		t.Fatal(err)
	}
	if status.Version != "v0.0-test" || status.Commands != 6 || status.Pages != 11 || status.ServerVersion != "test" {
		t.Errorf("status = %+v", status)
	}
	if r.header.Get("Content-Type") != "application/json" || r.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("headers = %v", r.header)
	}

	r = get(t, s, "/api/pages/osx/tar?lang=it")
	var page struct {
		Name, Platform, Language string
		Examples                 []struct{ Command string }
	}
	json.Unmarshal([]byte(r.body), &page)
	if r.code != 200 || page.Name != "tar" || page.Platform != "common" || page.Language != "it" || len(page.Examples) != 1 {
		t.Errorf("page = %d %+v", r.code, page)
	}
	for _, target := range []string{"/api/pages/linux/missing", "/api/pages/nope/tar"} {
		if r := get(t, s, target); r.code != 404 || !strings.Contains(r.body, `"error"`) {
			t.Errorf("%s: %d %s", target, r.code, r.body)
		}
	}

	r = get(t, s, "/api/search?q=ta")
	var search struct {
		Results []struct{ Name string } `json:"results"`
	}
	json.Unmarshal([]byte(r.body), &search)
	if len(search.Results) == 0 || search.Results[0].Name != "tar" {
		t.Errorf("search = %s", r.body)
	}
	r = get(t, s, "/api/search?q=")
	if !strings.Contains(r.body, `"results":[]`) {
		t.Errorf("empty search = %s", r.body)
	}
}

func TestAPIIndex(t *testing.T) {
	s := newServer(t, nil)
	r := get(t, s, "/api/index?lang=it")
	var idx struct {
		Language string
		Commands []struct {
			Name      string
			Platforms []string
			Summary   string
		}
	}
	if err := json.Unmarshal([]byte(r.body), &idx); err != nil {
		t.Fatal(err)
	}
	if idx.Language != "it" || len(idx.Commands) != 6 {
		t.Fatalf("index = %+v", idx)
	}
	for _, c := range idx.Commands {
		if c.Name == "tar" && c.Summary != "Utility di archiviazione." {
			t.Errorf("tar summary = %q", c.Summary)
		}
	}
	r = get(t, s, "/api/index", "Accept-Encoding", "gzip")
	if r.header.Get("Content-Encoding") != "gzip" {
		t.Fatal("index not gzipped")
	}
	zr, err := gzip.NewReader(strings.NewReader(r.body))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(zr)
	if !json.Valid(data) {
		t.Error("gzipped index is not JSON")
	}
	etag := r.header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on index")
	}
	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, `"other",W/` + etag, "*"} {
		if r := get(t, s, "/api/index", "If-None-Match", inm); r.code != http.StatusNotModified {
			t.Errorf("revalidation with %q: %d", inm, r.code)
		}
	}
	for _, inm := range []string{`"other"`, "W/" + etag + "x", ""} {
		if r := get(t, s, "/api/index", "If-None-Match", inm); r.code != http.StatusOK {
			t.Errorf("If-None-Match %q: %d, want 200", inm, r.code)
		}
	}
	r = get(t, s, "/api/index?lang=xx")
	if !strings.Contains(r.body, `"language":"en"`) {
		t.Error("unknown language did not fall back to en")
	}
}

func TestBasePath(t *testing.T) {
	s := newServer(t, map[string]string{"TLDR_BASE_PATH": "/docs/tldr"})
	if r := get(t, s, "/docs/tldr/tar", "User-Agent", "curl/8"); r.code != 200 {
		t.Errorf("page under base path: %d", r.code)
	}
	if r := get(t, s, "/docs/tldr/healthz"); r.code != 200 {
		t.Errorf("healthz under base path: %d", r.code)
	}
	if r := get(t, s, "/docs/tldr"); r.code != http.StatusMovedPermanently || r.header.Get("Location") != "/docs/tldr/" {
		t.Errorf("base without slash: %d %q", r.code, r.header.Get("Location"))
	}
	if r := get(t, s, "/tar"); r.code != 404 {
		t.Errorf("page outside base path: %d", r.code)
	}
	r := get(t, s, "/docs/tldr/tar", "Accept", browser)
	for _, want := range []string{`href="/docs/tldr/static/style.css"`, `href="/docs/tldr/gzip"`, `action="/docs/tldr/search"`} {
		if !strings.Contains(r.body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if r := get(t, s, "/docs/tldr/api/status"); r.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Error("CORS missing under base path")
	}
}

func TestSearchRateLimit(t *testing.T) {
	s := newServer(t, nil)
	limited := false
	for i := 0; i < int(searchBurst)+5; i++ {
		if get(t, s, "/search?q=tar").code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("search was never rate limited")
	}
	if r := get(t, s, "/tar"); r.code != 200 {
		t.Errorf("page lookups must not be rate limited: %d", r.code)
	}
}

func TestClientIP(t *testing.T) {
	trusted := clientIP{trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	tests := []struct {
		c      clientIP
		remote string
		xff    []string
		want   string
	}{
		{clientIP{}, "192.0.2.1:5", []string{"1.2.3.4"}, "192.0.2.1"},
		{trusted, "192.0.2.1:5", []string{"1.2.3.4"}, "192.0.2.1"},
		{trusted, "10.0.0.1:5", []string{"1.2.3.4"}, "1.2.3.4"},
		{trusted, "10.0.0.1:5", []string{"6.6.6.6, 1.2.3.4, 10.0.0.2"}, "1.2.3.4"},
		{trusted, "10.0.0.1:5", []string{"6.6.6.6", "1.2.3.4"}, "1.2.3.4"},
		{trusted, "10.0.0.1:5", []string{"garbage"}, "10.0.0.1"},
		{trusted, "10.0.0.1:5", nil, "10.0.0.1"},
		{trusted, "[::ffff:10.0.0.1]:5", []string{"1.2.3.4"}, "1.2.3.4"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tt.remote
		for _, v := range tt.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := tt.c.of(r).String(); got != tt.want {
			t.Errorf("remote %s xff %v → %s, want %s", tt.remote, tt.xff, got, tt.want)
		}
	}
}

func TestHomeUsesHost(t *testing.T) {
	s := newServer(t, nil)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "tldr.example.com"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "curl tldr.example.com/tar") {
		t.Errorf("usage = %s", rec.Body.String())
	}
	req.Host = "evil\x1b[31m.com"
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "\x1b") || !strings.Contains(rec.Body.String(), "curl localhost:8080/tar") {
		t.Errorf("unsafe host reflected: %q", rec.Body.String())
	}
}

func TestSetStore(t *testing.T) {
	s := newServer(t, nil)
	get(t, s, "/api/index") // fill the cache
	st, err := pages.Load("../../testdata/pages")
	if err != nil {
		t.Fatal(err)
	}
	s.SetStore(st)
	if r := get(t, s, "/api/index"); r.code != 200 {
		t.Errorf("index after swap: %d", r.code)
	}
}

func TestStatusReportsUpdater(t *testing.T) {
	s := newServer(t, nil)
	if r := get(t, s, "/api/status"); strings.Contains(r.body, `"update"`) {
		t.Errorf("update status without an updater: %s", r.body)
	}
	s.SetUpdateStatus(func() updater.Status {
		return updater.Status{Enabled: true, Interval: "24h0m0s", LastError: "boom"}
	})
	r := get(t, s, "/api/status")
	if !strings.Contains(r.body, `"update":{"enabled":true,"interval":"24h0m0s","last_error":"boom"}`) {
		t.Errorf("status: %s", r.body)
	}
}
