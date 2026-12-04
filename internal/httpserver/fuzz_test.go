package httpserver

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// FuzzHandler sends arbitrary paths, queries and headers. The server must
// never fail with a 5xx, never reflect raw markup into HTML, and always
// send its security headers.
func FuzzHandler(f *testing.F) {
	s := newServer(&testing.T{}, nil)
	for _, seed := range [][4]string{
		{"/tar", "lang=it", "text/html", "it-IT,it;q=0.9"},
		{"/linux/tar", "theme=dark&platform=osx", "", ""},
		{"/search", "q=<script>alert(1)</script>", "text/html", ""},
		{"/api/pages/common/tar", "lang=../../x", "", ""},
		{"/api/search", "q=%00%ff", "", "*"},
		{"/random", "", "text/html", "zh-Hant-TW"},
		{"/static/js/app.js", "", "", ""},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3])
	}
	f.Fuzz(func(t *testing.T, path, query, accept, acceptLang string) {
		u := &url.URL{Path: "/" + strings.TrimLeft(path, "/"), RawQuery: query}
		req, err := http.NewRequest("GET", "http://x"+u.RequestURI(), nil)
		if err != nil {
			return
		}
		req.RemoteAddr = "192.0.2.1:1234"
		req.Header.Set("Accept", accept)
		req.Header.Set("Accept-Language", acceptLang)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code >= 500 {
			t.Fatalf("%s %q: %d", u.Path, query, w.Code)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("missing security headers on %s", u.Path)
		}
		body := w.Body.String()
		if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			for _, bad := range []string{"<script>alert", "<img src=x", "javascript:alert"} {
				if strings.Contains(body, bad) {
					t.Fatalf("unescaped %q in HTML for %s?%s", bad, u.Path, query)
				}
			}
		}
	})
}
