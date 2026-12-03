package httpserver

import (
	"net/http"
	"strings"
)

// wantsHTML decides between HTML and text: ?plain and ?html force a format,
// otherwise HTML is served only when the client asks for text/html, which
// browsers do for navigation and curl/wget do not.
func wantsHTML(r *http.Request) bool {
	q := r.URL.Query()
	switch {
	case q.Has("plain"):
		return false
	case q.Has("html"):
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// terminalClients send ANSI colors by default.
var terminalClients = []string{"curl/", "wget/", "wget2/", "httpie/", "xh/", "powershell/"}

// wantsColor decides whether text output gets ANSI colors: ?nocolor and
// ?color force it, otherwise known terminal clients get colors.
func wantsColor(r *http.Request) bool {
	q := r.URL.Query()
	switch {
	case q.Has("nocolor"):
		return false
	case q.Has("color"):
		return true
	}
	ua := strings.ToLower(r.Header.Get("User-Agent"))
	for _, c := range terminalClients {
		if strings.HasPrefix(ua, c) || strings.Contains(ua, " "+c) {
			return true
		}
	}
	return false
}
