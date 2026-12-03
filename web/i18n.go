package web

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// Catalog holds the UI strings for every language in i18n/ and the native
// names of page languages. English is the source of truth: every other
// language falls back to it key by key.
type Catalog struct {
	strings map[string]map[string]string
	names   map[string]string
}

// SourceLang is the language every UI string exists in.
const SourceLang = "en"

// LoadCatalog reads the embedded i18n files.
func LoadCatalog() (*Catalog, error) {
	c := &Catalog{strings: map[string]map[string]string{}}
	files, err := fs.Glob(FS, "i18n/*.json")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		data, err := fs.ReadFile(FS, f)
		if err != nil {
			return nil, err
		}
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		name := strings.TrimSuffix(path.Base(f), ".json")
		if name == "languages" {
			c.names = m
			continue
		}
		c.strings[name] = m
	}
	if c.strings[SourceLang] == nil {
		return nil, fmt.Errorf("i18n/%s.json missing", SourceLang)
	}
	return c, nil
}

// UILang returns the UI language to use for a page language: the language
// itself, its base language (pt_BR → pt), or English.
func (c *Catalog) UILang(lang string) string {
	if c.strings[lang] != nil {
		return lang
	}
	if base, _, ok := strings.Cut(lang, "_"); ok && c.strings[base] != nil {
		return base
	}
	return SourceLang
}

// T returns the UI string for key in lang (falling back to English), with
// fmt-style arguments applied. Unknown keys return the key itself.
func (c *Catalog) T(lang, key string, args ...any) string {
	s, ok := c.strings[c.UILang(lang)][key]
	if !ok {
		if s, ok = c.strings[SourceLang][key]; !ok {
			return key
		}
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// Strings returns the given keys in lang, for client-side scripts.
func (c *Catalog) Strings(lang string, keys ...string) map[string]string {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		out[k] = c.T(lang, k)
	}
	return out
}

// Keys returns the keys defined for a UI language.
func (c *Catalog) Keys(lang string) []string {
	var out []string
	for k := range c.strings[lang] {
		out = append(out, k)
	}
	return out
}

// UILanguages returns the languages that have UI strings.
func (c *Catalog) UILanguages() []string {
	var out []string
	for l := range c.strings {
		out = append(out, l)
	}
	return out
}

// LanguageName returns a language's name in that language ("it" → "Italiano").
func (c *Catalog) LanguageName(code string) string {
	if n, ok := c.names[code]; ok {
		return n
	}
	return code
}
