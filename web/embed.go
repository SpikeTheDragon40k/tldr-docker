// Package web holds the HTML templates and static assets, embedded in the binary.
package web

import "embed"

// FS contains templates/, static/ and i18n/.
//
//go:embed templates static i18n
var FS embed.FS
