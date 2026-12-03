package web

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCatalog(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.T("it", "copy"); got != "Copia" {
		t.Errorf("it copy = %q", got)
	}
	if got := c.T("de", "copy"); got != "Copy" {
		t.Errorf("fallback = %q", got)
	}
	if got := c.T("it", "footer_commands", 3); got != "3 comandi" {
		t.Errorf("args = %q", got)
	}
	if got := c.T("en", "no_such_key"); got != "no_such_key" {
		t.Errorf("missing key = %q", got)
	}
	if c.UILang("pt_BR") != "en" || c.UILang("it") != "it" {
		t.Error("UILang")
	}
	if c.LanguageName("zh_TW") != "繁體中文" || c.LanguageName("xx") != "xx" {
		t.Error("LanguageName")
	}
}

// Every translation must use only keys that exist in English, with the
// same fmt verbs, so a translation can never break a page.
func TestTranslationsMatchEnglish(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	verbs := regexp.MustCompile(`%[a-z]`)
	en := c.strings[SourceLang]
	for _, lang := range c.UILanguages() {
		for k, v := range c.strings[lang] {
			src, ok := en[k]
			if !ok {
				t.Errorf("%s: key %q not in en.json", lang, k)
				continue
			}
			if !slices.Equal(verbs.FindAllString(src, -1), verbs.FindAllString(v, -1)) {
				t.Errorf("%s: %q has different format verbs: %q vs %q", lang, k, v, src)
			}
		}
		if lang != SourceLang && len(c.strings[lang]) != len(en) {
			for k := range en {
				if _, ok := c.strings[lang][k]; !ok {
					t.Logf("%s: untranslated key %q (falls back to English)", lang, k)
				}
			}
		}
	}
}

// Every key used by templates must exist in English.
func TestTemplateKeysExist(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	keyRe := regexp.MustCompile(`\.T "([a-z_]+)"`)
	files, _ := fs.Glob(FS, "templates/*.html")
	for _, f := range files {
		data, _ := fs.ReadFile(FS, f)
		for _, m := range keyRe.FindAllStringSubmatch(string(data), -1) {
			if _, ok := c.strings[SourceLang][m[1]]; !ok {
				t.Errorf("%s uses unknown key %q", f, m[1])
			}
		}
	}
	// Keys built in Go code.
	for _, k := range []string{"theme_light", "theme_auto", "theme_dark", "notice_untranslated", "notice_help_translate",
		"notice_platform", "search_title", "not_found_title", "api_title", "platform_auto"} {
		if _, ok := c.strings[SourceLang][k]; !ok {
			t.Errorf("Go code uses unknown key %q", k)
		}
	}
}

func TestLanguageNamesCoverCodes(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for code, name := range c.names {
		if strings.TrimSpace(name) == "" || !regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?$`).MatchString(code) {
			t.Errorf("bad language entry %q: %q", code, name)
		}
	}
}
