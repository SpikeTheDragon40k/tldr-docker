package pages

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Limits applied when loading a pages archive. Pages are untrusted input.
const (
	maxPageSize  = 256 << 10 // per page
	maxTotalSize = 256 << 20 // all pages, uncompressed
	maxFiles     = 200_000
)

// MetadataFile is the optional file at the archive root describing where the
// pages came from. It is written by the fetch-pages tool.
const MetadataFile = "tldr-server.json"

// DefaultLang is the language every other language falls back to.
const DefaultLang = "en"

var (
	langRe     = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?$`)
	platformRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// ValidLang reports whether s looks like a tldr language code (it, pt_BR…).
func ValidLang(s string) bool { return langRe.MatchString(s) }

// ValidPlatform reports whether s looks like a tldr platform name.
func ValidPlatform(s string) bool { return platformRe.MatchString(s) }

// Info describes the loaded pages.
type Info struct {
	Version   string    `json:"version"`          // upstream release tag
	UpdatedAt time.Time `json:"updated_at"`       // when the pages were fetched
	SHA256    string    `json:"sha256,omitempty"` // checksum of the upstream archive
	Source    string    `json:"source,omitempty"` // where they were fetched from
}

type key struct{ lang, platform string }

type entry struct {
	raw     []byte
	summary string
}

type command struct {
	name  string
	pages map[key]*entry
}

// Store is an immutable, in-memory set of pages. It is safe for concurrent use.
type Store struct {
	info      Info
	cmds      map[string]*command
	names     []string // sorted
	langs     []string // sorted, DefaultLang first
	platforms []string // sorted
	pageCount int
}

// Load reads pages from a directory (tldr-pages layout: pages/, pages.it/…)
// or from a .tar.gz archive with the same layout.
func Load(p string) (*Store, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	b := newBuilder()
	if st.IsDir() {
		err = b.addFS(os.DirFS(p))
	} else {
		var f *os.File
		if f, err = os.Open(p); err != nil {
			return nil, err
		}
		defer f.Close()
		err = b.addTarGz(f)
	}
	if err != nil {
		return nil, fmt.Errorf("load pages from %s: %w", p, err)
	}
	return b.build()
}

// LoadArchive reads pages from a .tar.gz stream in tldr-pages layout.
func LoadArchive(r io.Reader) (*Store, error) {
	b := newBuilder()
	if err := b.addTarGz(r); err != nil {
		return nil, fmt.Errorf("load pages: %w", err)
	}
	return b.build()
}

type builder struct {
	s     *Store
	total int64
	files int
}

func newBuilder() *builder {
	return &builder{s: &Store{cmds: map[string]*command{}}}
}

func (b *builder) addFS(fsys fs.FS) error {
	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f, err := fsys.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		return b.add(p, f, info.Size())
	})
}

func (b *builder) addTarGz(r io.Reader) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue // no links, devices or directories
		}
		if err := b.add(h.Name, tr, h.Size); err != nil {
			return err
		}
	}
}

// add reads one file of declared size from r.
func (b *builder) add(name string, r io.Reader, size int64) error {
	b.files++
	if b.files > maxFiles {
		return fmt.Errorf("too many files (limit %d)", maxFiles)
	}
	name = strings.TrimPrefix(name, "./")
	if name != path.Clean(name) || strings.HasPrefix(name, "/") || slices.Contains(strings.Split(name, "/"), "..") {
		return fmt.Errorf("unsafe path %q", name)
	}
	isMeta := name == MetadataFile
	lang, platform, cmd, ok := Classify(name)
	if !isMeta && !ok {
		return nil // LICENSE.md, index.json, …
	}

	if size < 0 || size > maxPageSize {
		return fmt.Errorf("%s: file too large", name)
	}
	// Exact-size buffer: pages stay in memory for the server's lifetime.
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	b.total += int64(len(data))
	if b.total > maxTotalSize {
		return fmt.Errorf("pages too large (limit %d bytes)", maxTotalSize)
	}

	if isMeta {
		if err := json.Unmarshal(data, &b.s.info); err != nil {
			return fmt.Errorf("%s: %w", MetadataFile, err)
		}
		return nil
	}

	k := key{lang, platform}
	c := b.s.cmds[cmd]
	if c == nil {
		c = &command{name: cmd, pages: map[key]*entry{}}
		b.s.cmds[cmd] = c
	}
	if _, dup := c.pages[k]; dup {
		// pages/ and pages.en/ hold the same English pages: pages/ wins.
		if !strings.HasPrefix(name, "pages/") {
			return nil
		}
		b.s.pageCount--
	}
	c.pages[k] = &entry{raw: data, summary: Parse(data).Summary()}
	b.s.pageCount++
	return nil
}

// Classify maps an archive path like "pages.it/common/tar.md" to its parts.
// ok is false for anything that is not a valid page path.
func Classify(name string) (lang, platform, cmd string, ok bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 3 || !strings.HasSuffix(parts[2], ".md") {
		return "", "", "", false
	}
	lang = DefaultLang
	if dir := parts[0]; dir != "pages" {
		l, found := strings.CutPrefix(dir, "pages.")
		if !found || !ValidLang(l) {
			return "", "", "", false
		}
		lang = l
	}
	platform = parts[1]
	cmd = strings.TrimSuffix(parts[2], ".md")
	if !ValidPlatform(platform) || !validName(cmd) {
		return "", "", "", false
	}
	return lang, platform, cmd, true
}

func validName(s string) bool {
	if s == "" || len(s) > 64 || Sanitize(s) != s {
		return false
	}
	return !strings.ContainsAny(s, "/\\ ")
}

func (b *builder) build() (*Store, error) {
	s := b.s
	if len(s.cmds) == 0 {
		return nil, errors.New("no pages found")
	}
	langs, platforms := map[string]bool{}, map[string]bool{}
	for name, c := range s.cmds {
		s.names = append(s.names, name)
		for k := range c.pages {
			langs[k.lang] = true
			platforms[k.platform] = true
		}
	}
	slices.Sort(s.names)
	for l := range langs {
		if l != DefaultLang {
			s.langs = append(s.langs, l)
		}
	}
	slices.Sort(s.langs)
	if langs[DefaultLang] {
		s.langs = append([]string{DefaultLang}, s.langs...)
	}
	for p := range platforms {
		s.platforms = append(s.platforms, p)
	}
	slices.Sort(s.platforms)
	return s, nil
}

// Info returns metadata about the loaded pages.
func (s *Store) Info() Info { return s.info }

// Names returns all command names, sorted. The slice must not be modified.
func (s *Store) Names() []string { return s.names }

// Languages returns all languages, DefaultLang first.
func (s *Store) Languages() []string { return s.langs }

// Platforms returns all platforms, sorted.
func (s *Store) Platforms() []string { return s.platforms }

// PageCount returns the number of page files (all languages and platforms).
func (s *Store) PageCount() int { return s.pageCount }

// HasPlatform reports whether any page exists for platform.
func (s *Store) HasPlatform(p string) bool {
	_, ok := slices.BinarySearch(s.platforms, p)
	return ok
}

// HasLang reports whether any page exists in lang.
func (s *Store) HasLang(l string) bool { return slices.Contains(s.langs, l) }

// Has reports whether a command exists in any language or platform.
func (s *Store) Has(name string) bool { return s.cmds[name] != nil }

// Result is a resolved page lookup.
type Result struct {
	Page     *Page
	Raw      []byte
	Name     string
	Platform string // platform actually served
	Lang     string // language actually served

	RequestedPlatform string // "" when none was requested
	RequestedLang     string
}

// PlatformFallback reports whether the page comes from another platform
// than the one requested. Falling back to "common" is expected and does not
// count.
func (r *Result) PlatformFallback() bool {
	return r.RequestedPlatform != "" && r.Platform != r.RequestedPlatform && r.Platform != "common"
}

// LangFallback reports whether the page is in another language than requested.
func (r *Result) LangFallback() bool { return r.Lang != r.RequestedLang }

// Resolve finds the best page for a command, like the official clients:
// platforms are tried in order platform, common, then all others (linux,
// osx and windows first when no platform is preferred), and for each
// platform the languages lang, its base language (pt_BR → pt), DefaultLang.
// An explicitly chosen platform therefore wins over a translation.
func (s *Store) Resolve(name, platform, lang string) (*Result, bool) {
	c := s.cmds[NormalizeName(name)]
	if c == nil {
		return nil, false
	}
	if lang == "" {
		lang = DefaultLang
	}
	for _, p := range s.platformOrder(platform) {
		for _, l := range langOrder(lang) {
			if e := c.pages[key{l, p}]; e != nil {
				return &Result{
					Page: Parse(e.raw), Raw: e.raw, Name: c.name,
					Platform: p, Lang: l,
					RequestedPlatform: platform, RequestedLang: lang,
				}, true
			}
		}
	}
	return nil, false
}

// Summary returns the first description line of a command in lang, falling
// back like Resolve but without parsing the page.
func (s *Store) Summary(name, lang string) string {
	c := s.cmds[name]
	if c == nil {
		return ""
	}
	for _, l := range langOrder(lang) {
		for _, p := range s.platformOrder("") {
			if e := c.pages[key{l, p}]; e != nil {
				return e.summary
			}
		}
	}
	return ""
}

// CommandPlatforms returns the platforms a command exists on, in any language.
func (s *Store) CommandPlatforms(name string) []string {
	c := s.cmds[name]
	if c == nil {
		return nil
	}
	var out []string
	for k := range c.pages {
		if !slices.Contains(out, k.platform) {
			out = append(out, k.platform)
		}
	}
	slices.Sort(out)
	return out
}

// CommandLanguages returns the languages a command is available in on
// platform, DefaultLang first.
func (s *Store) CommandLanguages(name, platform string) []string {
	c := s.cmds[name]
	if c == nil {
		return nil
	}
	var out []string
	for k := range c.pages {
		if k.platform == platform && k.lang != DefaultLang {
			out = append(out, k.lang)
		}
	}
	slices.Sort(out)
	if c.pages[key{DefaultLang, platform}] != nil {
		out = append([]string{DefaultLang}, out...)
	}
	return out
}

func langOrder(lang string) []string {
	order := []string{lang}
	if base, _, ok := strings.Cut(lang, "_"); ok {
		order = append(order, base)
	}
	if lang != DefaultLang {
		order = append(order, DefaultLang)
	}
	return order
}

var preferredPlatforms = []string{"common", "linux", "osx", "windows"}

func (s *Store) platformOrder(pref string) []string {
	order := make([]string, 0, len(s.platforms)+2)
	if pref != "" {
		order = append(order, pref, "common")
	} else {
		order = append(order, preferredPlatforms...)
	}
	for _, p := range s.platforms {
		if !slices.Contains(order, p) {
			order = append(order, p)
		}
	}
	return order
}

// NormalizeName turns user input into a page name: lower case, trimmed,
// spaces replaced by dashes ("git commit" → "git-commit").
func NormalizeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.Join(strings.Fields(s), "-")
}
