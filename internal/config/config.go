// Package config reads and validates tldr-server settings from the environment.
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/updater"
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
	SSHPort        int            // TLDR_SSH_PORT, 0 disables SSH
	SSHAuth        string         // TLDR_SSH_AUTH: SSHAuthNone or SSHAuthKeys
	SSHMaxPerIP    int            // TLDR_SSH_MAX_PER_IP: concurrent SSH connections per client address
	UpdateInterval time.Duration  // TLDR_UPDATE_INTERVAL, 0 disables runtime updates
	SourceURL      string         // TLDR_SOURCE_URL: release base URL or local directory
}

// SSH authentication modes.
const (
	SSHAuthNone = "none" // anyone may connect
	SSHAuthKeys = "keys" // only keys listed in AuthorizedKeysFile
)

// Files in the data directory.
const (
	PagesFileName      = "pages.tar.gz"
	HostKeyFileName    = "ssh_host_ed25519_key"
	AuthorizedKeysName = "authorized_keys"
)

// DataPagesFile is the pages archive in the data directory that takes
// precedence over the baked-in pages.
func (c *Config) DataPagesFile() string { return filepath.Join(c.DataDir, PagesFileName) }

// HostKeyFile is the persisted SSH host key.
func (c *Config) HostKeyFile() string { return filepath.Join(c.DataDir, HostKeyFileName) }

// AuthorizedKeysFile lists the keys allowed when SSHAuth is SSHAuthKeys.
func (c *Config) AuthorizedKeysFile() string { return filepath.Join(c.DataDir, AuthorizedKeysName) }

// Defaults for settings that have one.
const (
	DefaultHTTPPort  = 8080
	DefaultDataDir   = "/data"
	DefaultPagesFile = "/usr/share/tldr-server/pages.tar.gz"
	DefaultSSHPort   = 2222
	DefaultSSHPerIP  = 32
	MaxSSHPerIP      = 256 // the server's total connection limit
	DefaultInterval  = 24 * time.Hour
	MinInterval      = time.Hour
	DefaultSourceURL = updater.DefaultSource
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
	if c.SSHPort, err = strconv.Atoi(get("TLDR_SSH_PORT", strconv.Itoa(DefaultSSHPort))); err != nil || c.SSHPort < 0 || c.SSHPort > 65535 {
		return nil, fmt.Errorf("TLDR_SSH_PORT: must be a port number (1-65535), or 0 to disable SSH")
	}
	if c.SSHPort != 0 && c.SSHPort == c.HTTPPort {
		return nil, fmt.Errorf("TLDR_SSH_PORT: must differ from TLDR_HTTP_PORT")
	}
	if c.SSHMaxPerIP, err = strconv.Atoi(get("TLDR_SSH_MAX_PER_IP", strconv.Itoa(DefaultSSHPerIP))); err != nil || c.SSHMaxPerIP < 1 || c.SSHMaxPerIP > MaxSSHPerIP {
		return nil, fmt.Errorf("TLDR_SSH_MAX_PER_IP: must be a number from 1 to %d", MaxSSHPerIP)
	}
	switch c.SSHAuth = strings.ToLower(get("TLDR_SSH_AUTH", SSHAuthNone)); c.SSHAuth {
	case SSHAuthNone, SSHAuthKeys:
	default:
		return nil, fmt.Errorf("TLDR_SSH_AUTH: must be %q or %q", SSHAuthNone, SSHAuthKeys)
	}

	if c.UpdateInterval, err = parseInterval(get("TLDR_UPDATE_INTERVAL", "24h")); err != nil {
		return nil, fmt.Errorf("TLDR_UPDATE_INTERVAL: %w", err)
	}
	c.SourceURL = get("TLDR_SOURCE_URL", DefaultSourceURL)
	if err := checkSource(c.SourceURL); err != nil {
		return nil, fmt.Errorf("TLDR_SOURCE_URL: %w", err)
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

// parseInterval accepts Go durations ("12h", "90m"), days ("7d") and "0".
func parseInterval(s string) (time.Duration, error) {
	if s == "0" {
		return 0, nil
	}
	var d time.Duration
	var err error
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var days int
		if days, err = strconv.Atoi(n); err == nil {
			if days > 365 {
				return 0, fmt.Errorf("at most 365d")
			}
			d = time.Duration(days) * 24 * time.Hour
		}
	} else {
		d, err = time.ParseDuration(s)
	}
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration like 24h, 7d or 0", s)
	}
	if d == 0 {
		return 0, nil
	}
	if d < MinInterval {
		return 0, fmt.Errorf("must be at least %v, or 0 to disable", MinInterval)
	}
	return d, nil
}

// checkSource accepts an http(s) URL or an absolute directory path.
func checkSource(s string) error {
	if strings.HasPrefix(s, "/") {
		if strings.ContainsAny(s, "\x00") {
			return fmt.Errorf("invalid path")
		}
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("must be an http(s) URL without credentials or query, or an absolute directory path")
	}
	return nil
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
