package render

import (
	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// JSONPage is the API representation of a page.
type JSONPage struct {
	Name              string        `json:"name"`
	Title             string        `json:"title"`
	Platform          string        `json:"platform"`
	Language          string        `json:"language"`
	RequestedPlatform string        `json:"requested_platform,omitempty"`
	RequestedLanguage string        `json:"requested_language"`
	Description       []string      `json:"description"`
	MoreInfo          string        `json:"more_info,omitempty"`
	Examples          []JSONExample `json:"examples"`
	Notices           []string      `json:"notices,omitempty"`
	Source            string        `json:"source"`
	Markdown          string        `json:"markdown"`
}

// JSONExample is the API representation of one example.
type JSONExample struct {
	Description string      `json:"description"`
	Command     string      `json:"command"` // as written, with {{placeholders}}
	Tokens      []JSONToken `json:"tokens"`
}

// JSONToken is a piece of a command.
type JSONToken struct {
	Text        string `json:"text"`
	Placeholder bool   `json:"placeholder,omitempty"`
}

// JSON converts a resolved page to its API representation. Description
// text keeps the page's Markdown-style `code` and <url> markers.
func JSON(r *pages.Result) JSONPage {
	p := JSONPage{
		Name:              r.Name,
		Title:             r.Page.Title,
		Platform:          r.Platform,
		Language:          r.Lang,
		RequestedPlatform: r.RequestedPlatform,
		RequestedLanguage: r.RequestedLang,
		Description:       []string{},
		MoreInfo:          r.Page.MoreInfo,
		Examples:          []JSONExample{},
		Notices:           Notices(r),
		Source:            SourceURL(r),
		Markdown:          pages.SanitizeText(string(r.Raw)),
	}
	for _, line := range r.Page.Description {
		p.Description = append(p.Description, markdownInline(line))
	}
	for _, ex := range r.Page.Examples {
		je := JSONExample{
			Description: markdownInline(ex.Description),
			Command:     ex.Raw,
			Tokens:      []JSONToken{},
		}
		for _, t := range ex.Command {
			je.Tokens = append(je.Tokens, JSONToken{Text: t.Text, Placeholder: t.Placeholder})
		}
		p.Examples = append(p.Examples, je)
	}
	return p
}

func markdownInline(spans []pages.Inline) string {
	var s string
	for _, sp := range spans {
		switch sp.Kind {
		case pages.Code:
			s += "`" + sp.Text + "`"
		case pages.Link:
			s += "<" + sp.Text + ">"
		default:
			s += sp.Text
		}
	}
	return s
}
