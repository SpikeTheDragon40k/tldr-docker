package render

import (
	"fmt"
	"io"
	"strings"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// ContributeURL is where people can add missing pages.
const ContributeURL = UpstreamRepo + "/blob/main/CONTRIBUTING.md"

// List writes command names with their summaries in lang, aligned in two
// columns, or "No matches." when names is empty.
func List(w io.Writer, st *pages.Store, names []string, lang string) error {
	var b strings.Builder
	width := 0
	for _, n := range names {
		width = max(width, len(n))
	}
	for _, n := range names {
		fmt.Fprintf(&b, "%-*s  %s\n", width, n, st.Summary(n, lang))
	}
	if len(names) == 0 {
		b.WriteString("No matches.\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// NotFound writes the message for a missing page. An empty name means the
// requested name was invalid.
func NotFound(w io.Writer, name string, suggestions []string) error {
	var b strings.Builder
	if name != "" {
		fmt.Fprintf(&b, "tldr: no page for %q.\n", name)
	} else {
		b.WriteString("tldr: invalid command name.\n")
	}
	if len(suggestions) > 0 {
		fmt.Fprintf(&b, "Did you mean: %s?\n", strings.Join(suggestions, ", "))
	}
	b.WriteString("Missing a page? Contribute it: " + ContributeURL + "\n")
	_, err := io.WriteString(w, b.String())
	return err
}
