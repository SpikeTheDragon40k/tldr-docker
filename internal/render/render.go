// Package render turns resolved pages into output formats. All frontends
// (curl text, HTML, JSON) share it so they never disagree about content.
package render

import (
	"fmt"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// UpstreamRepo is the tldr-pages repository pages come from.
const UpstreamRepo = "https://github.com/tldr-pages/tldr"

// SourceURL links to the page's source file in the upstream repository.
func SourceURL(r *pages.Result) string {
	dir := "pages"
	if r.Lang != pages.DefaultLang {
		dir += "." + r.Lang
	}
	return fmt.Sprintf("%s/blob/main/%s/%s/%s.md", UpstreamRepo, dir, r.Platform, r.Name)
}

// Notices explains fallbacks that happened while resolving a page.
func Notices(r *pages.Result) []string {
	var out []string
	if r.LangFallback() {
		out = append(out, fmt.Sprintf("This page is not available in %q yet; showing %q. Translations are welcome: %s",
			r.RequestedLang, r.Lang, UpstreamRepo))
	}
	if r.PlatformFallback() {
		out = append(out, fmt.Sprintf("No %q page found; showing the %q page.", r.RequestedPlatform, r.Platform))
	}
	return out
}
