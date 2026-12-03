package httpserver

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/config"
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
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
		if !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			strings.Contains(h.Get("Content-Security-Policy"), "unsafe-inline") {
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

func TestHTMLNoInlineCode(t *testing.T) {
	s := newServer(t, nil)
	for _, target := range []string{"/", "/tar", "/search?q=ta", "/missing"} {
		r := get(t, s, target, "Accept", browser)
		for _, bad := range []string{"<script", "<style", " style=", " onerror=", " onclick=", "javascript:"} {
			if strings.Contains(strings.ToLower(r.body), bad) {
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
	for _, bad := range []string{"<script", "<img", "<b>", "\x1b"} {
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
		`<html lang="it">`,
		`<h1>tar</h1>`,
		`<a href="/gzip?lang=it"><code>gzip</code></a>`,
		`<span class="ph">percorso/del/file.tar</span>`,
		`<a href="/linux/tar?lang=it">linux</a>`,
		`<a href="/common/tar?lang=en">en</a>`,
		`https://github.com/tldr-pages/tldr/blob/main/pages.it/common/tar.md`,
		`<input type="hidden" name="lang" value="it">`,
		`pages v0.0-test · updated 2026-01-02`,
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("page HTML missing %q", want)
		}
	}
	r = get(t, s, "/gzip?lang=ar", "Accept", browser)
	if !strings.Contains(r.body, `<article class="page" lang="ar" dir="rtl">`) {
		t.Error("RTL page without dir=rtl")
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

	r = get(t, s, "/api/pages/linux/tar?lang=it")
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

func TestRateLimiterRefills(t *testing.T) {
	l := newRateLimiter(1, 2)
	defer l.stop()
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	a := netip.MustParseAddr("192.0.2.1")
	b := netip.MustParseAddr("192.0.2.2")
	for i, want := range []bool{true, true, false} {
		if got := l.allow(a); got != want {
			t.Fatalf("request %d: allowed = %v, want %v", i, got, want)
		}
	}
	if !l.allow(b) {
		t.Fatal("limit shared between clients")
	}
	now = now.Add(time.Second)
	if !l.allow(a) || l.allow(a) {
		t.Fatal("refill wrong")
	}
	now = now.Add(idleExpiry)
	l.mu.Lock()
	l.evictIdle(now, idleExpiry)
	n := len(l.buckets)
	l.mu.Unlock()
	if n != 0 {
		t.Errorf("%d idle buckets kept", n)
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
