// Package config reads and validates tldr-server settings from the environment.
package config

import (
	"fmt"
	"net/netip"
	"path"
	"strconv"
	"strings"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// Config holds the server settings.
type Config struct {
	HTTPPort       int            // TLDR_HTTP_PORT
	BasePath       string         // TLDR_BASE_PATH, always starts and ends with "/"
	Lang           string         // TLDR_LANG
	Platform       string         // TLDR_PLATFORM, "" means auto
	LogQueries     bool           // TLDR_LOG_QUERIES
	DataDir        string         // TLDR_DATA_DIR
	PagesFile      string         // TLDR_PAGES_FILE: baked-in pages (archive or directory)
	TrustedProxies []netip.Prefix // TLDR_TRUSTED_PROXIES
}

// Defaults for settings that have one.
const (
	DefaultHTTPPort  = 8080
	DefaultDataDir   = "/data"
	DefaultPagesFile = "/usr/share/tldr-server/pages.tar.gz"
)

// FromEnv builds a Config from an environment lookup function such as
// os.LookupEnv, applying defaults and validating every value.
func FromEnv(lookup func(string) (string, bool)) (*Config, error) {
	get := func(k, def string) string {
		if v, ok := lookup(k); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	c := &Config{
		DataDir:   get("TLDR_DATA_DIR", DefaultDataDir),
		PagesFile: get("TLDR_PAGES_FILE", DefaultPagesFile),
	}
	var err error

	if c.HTTPPort, err = strconv.Atoi(get("TLDR_HTTP_PORT", strconv.Itoa(DefaultHTTPPort))); err != nil || c.HTTPPort < 1 || c.HTTPPort > 65535 {
		return nil, fmt.Errorf("TLDR_HTTP_PORT: must be a port number (1-65535)")
	}

	c.BasePath, err = normalizeBasePath(get("TLDR_BASE_PATH", "/"))
	if err != nil {
		return nil, fmt.Errorf("TLDR_BASE_PATH: %w", err)
	}

	c.Lang = get("TLDR_LANG", pages.DefaultLang)
	if !pages.ValidLang(c.Lang) {
		return nil, fmt.Errorf("TLDR_LANG: %q is not a language code like en, it or pt_BR", c.Lang)
	}

	c.Platform = strings.ToLower(get("TLDR_PLATFORM", "auto"))
	if c.Platform == "auto" {
		c.Platform = ""
	} else if !pages.ValidPlatform(c.Platform) {
		return nil, fmt.Errorf("TLDR_PLATFORM: %q is not a platform name like linux or common", c.Platform)
	}

	if c.LogQueries, err = strconv.ParseBool(get("TLDR_LOG_QUERIES", "false")); err != nil {
		return nil, fmt.Errorf("TLDR_LOG_QUERIES: must be true or false")
	}

	if v := get("TLDR_TRUSTED_PROXIES", ""); v != "" {
		for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
			p, err := parsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("TLDR_TRUSTED_PROXIES: %q: %w", s, err)
			}
			c.TrustedProxies = append(c.TrustedProxies, p)
		}
	}
	return c, nil
}

func normalizeBasePath(p string) (string, error) {
	for _, r := range p {
		if r <= ' ' || r == 0x7f || strings.ContainsRune(`"'<>\?#%`, r) {
			return "", fmt.Errorf("invalid character %q", r)
		}
	}
	p = path.Clean("/" + p)
	if p != "/" {
		p += "/"
	}
	return p, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}
