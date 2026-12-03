package httpserver

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/render"
	"github.com/spikethedragon40k/tldr-docker/web"
)

// translateURL is where the language fallback notice sends contributors.
const translateURL = render.UpstreamRepo + "/blob/main/CONTRIBUTING.md#translations"

// jsStrings are the UI strings client-side scripts need.
var jsStrings = []string{"copy", "copy_command", "copied", "copy_failed", "search_no_matches"}

var themes = []struct{ value, icon, key string }{
	{"light", "☀", "theme_light"},
	{"auto", "◐", "theme_auto"},
	{"dark", "☾", "theme_dark"},
}

type option struct {
	Value, Label string
	Selected     bool
}

type hidden struct{ Name, Value string }

type themeLink struct {
	Value, Icon, Label, URL string
	Current                 bool
}

type notice struct{ Text, LinkText, LinkURL string }

// view is the data every HTML template receives.
type view struct {
	cat   *web.Catalog
	store *pages.Store
	req   request
	path  string     // current path including the base path
	query url.Values // current query string

	Base, Title, Query, Origin string
	UILang                     string // language of the interface (html lang)
	Lang                       string // requested content language
	LangParam                  string // non-empty when ?lang= was given
	Theme                      string // server-side theme override from ?theme=
	Info                       pages.Info
	UpdatedAt                  string
	Commands, Languages        int
	ServerVersion              string
	JS                         map[string]string

	// Preference controls in the top bar.
	PlatformOptions []option
	PlatformAction  string
	PlatformHidden  []hidden
	LangOptions     []option
	LangAction      string
	LangHidden      []hidden
	ThemeLinks      []themeLink

	// Page view.
	Result       *pages.Result
	RTL          bool
	Notices      []notice
	Source       string
	Platforms    []string
	Translations []option
	Placeholders []string

	// Search and not-found views.
	Results []apiItem
	Missing string
}

func (s *Server) newView(r *http.Request, st *pages.Store, p request) *view {
	v := &view{
		cat:           s.cat,
		store:         st,
		req:           p,
		path:          s.cfg.BasePath + strings.TrimPrefix(r.URL.Path, "/"),
		query:         r.URL.Query(),
		Base:          s.cfg.BasePath,
		Origin:        s.origin(r),
		UILang:        s.cat.UILang(p.lang),
		Lang:          p.lang,
		Info:          st.Info(),
		Commands:      len(st.Names()),
		Languages:     len(st.Languages()),
		ServerVersion: s.version,
	}
	if p.langSet {
		v.LangParam = p.lang
	}
	switch t := v.query.Get("theme"); t {
	case "light", "dark", "auto":
		v.Theme = t
	}
	if t := st.Info().UpdatedAt; !t.IsZero() {
		v.UpdatedAt = t.UTC().Format(time.DateOnly)
	}
	v.JS = s.cat.Strings(p.lang, jsStrings...)
	return v
}

// setResult fills the page-specific fields.
func (v *view) setResult(res *pages.Result) {
	v.Title = res.Page.Title
	v.Result = res
	v.RTL = rtlLangs[strings.SplitN(res.Lang, "_", 2)[0]]
	v.Source = render.SourceURL(res)
	v.Platforms = v.store.CommandPlatforms(res.Name)
	for _, l := range v.store.CommandLanguages(res.Name, res.Platform) {
		v.Translations = append(v.Translations, option{Value: l, Label: v.cat.LanguageName(l), Selected: l == res.Lang})
	}
	if res.LangFallback() {
		v.Notices = append(v.Notices, notice{
			Text:     v.T("notice_untranslated", v.cat.LanguageName(res.RequestedLang), v.cat.LanguageName(res.Lang)),
			LinkText: v.T("notice_help_translate"),
			LinkURL:  translateURL,
		})
	}
	if res.PlatformFallback() {
		v.Notices = append(v.Notices, notice{Text: v.T("notice_platform", res.RequestedPlatform, res.Platform)})
	}
	seen := map[string]bool{}
	for _, ex := range res.Page.Examples {
		for _, t := range ex.Command {
			if t.Placeholder && !seen[t.Text] {
				seen[t.Text] = true
				v.Placeholders = append(v.Placeholders, t.Text)
			}
		}
	}
}

// buildControls fills the platform, language and theme controls. They work
// as plain GET forms and links without JavaScript.
func (v *view) buildControls() {
	current := v.req.platform
	v.PlatformAction = v.path
	if v.Result != nil {
		current = v.Result.Platform
		// /{cmd}?platform= works for every platform, also from /{platform}/{cmd}.
		v.PlatformAction = v.Base + url.PathEscape(v.Result.Name)
	}
	v.PlatformOptions = []option{{Value: "", Label: v.T("platform_auto"), Selected: current == ""}}
	for _, p := range v.store.Platforms() {
		v.PlatformOptions = append(v.PlatformOptions, option{Value: p, Label: p, Selected: p == current})
	}
	v.PlatformHidden = v.keep("lang", "q", "theme")

	v.LangAction = v.path
	for _, l := range v.store.Languages() {
		v.LangOptions = append(v.LangOptions, option{Value: l, Label: v.cat.LanguageName(l), Selected: l == v.Lang})
	}
	v.LangHidden = v.keep("platform", "q", "theme")

	for _, t := range themes {
		q := url.Values{}
		for k, vals := range v.query {
			q[k] = vals
		}
		q.Set("theme", t.value)
		v.ThemeLinks = append(v.ThemeLinks, themeLink{
			Value: t.value, Icon: t.icon, Label: v.T(t.key),
			URL:     v.path + "?" + q.Encode(),
			Current: v.Theme == t.value || (v.Theme == "" && t.value == "auto"),
		})
	}
}

// keep returns the current query parameters named in keys as hidden fields.
func (v *view) keep(keys ...string) []hidden {
	var out []hidden
	for _, k := range keys {
		if val := v.query.Get(k); val != "" && utf8Short(val) {
			out = append(out, hidden{k, val})
		}
	}
	return out
}

func utf8Short(s string) bool { return len(s) <= 256 }

// T translates a UI string into the interface language.
func (v *view) T(key string, args ...any) string { return v.cat.T(v.UILang, key, args...) }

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

// acceptLanguage picks the first language from an Accept-Language header
// that has pages ("pt-BR" → pt_BR, "zh-Hant" → zh_TW, "de-AT" → de).
func acceptLanguage(header string, has func(string) bool) string {
	if len(header) > 512 {
		header = header[:512]
	}
	type cand struct {
		tag string
		q   float64
	}
	var cands []cand
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				q = f
			}
		}
		if tag != "" && tag != "*" && q > 0 {
			cands = append(cands, cand{tag, q})
		}
	}
	slices.SortStableFunc(cands, func(a, b cand) int {
		switch {
		case a.q > b.q:
			return -1
		case a.q < b.q:
			return 1
		}
		return 0
	})
	for _, c := range cands {
		parts := strings.Split(c.tag, "-")
		base := strings.ToLower(parts[0])
		var tries []string
		if len(parts) > 1 {
			region := strings.ToUpper(parts[len(parts)-1])
			if base == "zh" && (strings.EqualFold(parts[1], "Hant") || region == "TW" || region == "HK" || region == "MO") {
				region = "TW"
			}
			tries = append(tries, base+"_"+region)
		}
		tries = append(tries, base)
		if base == "pt" {
			tries = append(tries, "pt_PT", "pt_BR")
		}
		if base == "nb" || base == "nn" {
			tries = append(tries, "no")
		}
		for _, t := range tries {
			if pages.ValidLang(t) && has(t) {
				return t
			}
		}
	}
	return ""
}
