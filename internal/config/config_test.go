package config

import (
	"net/netip"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestDefaults(t *testing.T) {
	c, err := FromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPPort != 8080 || c.BasePath != "/" || c.Lang != "en" || c.Platform != "" ||
		c.LogQueries || c.DataDir != DefaultDataDir || c.PagesFile != DefaultPagesFile || c.TrustedProxies != nil {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if c.SSHPort != 2222 || c.SSHMaxPerIP != 32 || c.SSHAuth != SSHAuthNone || c.UpdateInterval != 24*time.Hour || c.SourceURL != DefaultSourceURL {
		t.Errorf("unexpected SSH/update defaults: %+v", c)
	}
	if c.HostKeyFile() != "/data/ssh_host_ed25519_key" || c.AuthorizedKeysFile() != "/data/authorized_keys" || c.DataPagesFile() != "/data/pages.tar.gz" {
		t.Errorf("data files: %s %s %s", c.HostKeyFile(), c.AuthorizedKeysFile(), c.DataPagesFile())
	}
}

func TestSSHAndUpdate(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"TLDR_SSH_PORT":        "0",
		"TLDR_SSH_MAX_PER_IP":  "100",
		"TLDR_SSH_AUTH":        "Keys",
		"TLDR_UPDATE_INTERVAL": "0",
		"TLDR_SOURCE_URL":      "/srv/mirror",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.SSHPort != 0 || c.SSHMaxPerIP != 100 || c.SSHAuth != SSHAuthKeys || c.UpdateInterval != 0 || c.SourceURL != "/srv/mirror" {
		t.Errorf("unexpected config: %+v", c)
	}
	for in, want := range map[string]time.Duration{"7d": 7 * 24 * time.Hour, "90m": 90 * time.Minute, "1h": time.Hour, "0s": 0} {
		if got, err := parseInterval(in); err != nil || got != want {
			t.Errorf("parseInterval(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"59m", "-1h", "1x", "d", "1000d", "1.5d"} {
		if _, err := parseInterval(bad); err == nil {
			t.Errorf("interval %q accepted", bad)
		}
	}
	for _, bad := range []string{"https://user:pw@mirror/x", "https://mirror/x?a=b", "mirror/x", "https://", "javascript:alert(1)"} {
		if err := checkSource(bad); err == nil {
			t.Errorf("source %q accepted", bad)
		}
	}
	for _, good := range []string{"https://mirror.internal/tldr/v2.3", "http://10.0.0.1:8000"} {
		if err := checkSource(good); err != nil {
			t.Errorf("source %q: %v", good, err)
		}
	}
}

func TestValues(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"TLDR_HTTP_PORT":       "9000",
		"TLDR_BASE_PATH":       "tldr",
		"TLDR_LANG":            "pt_BR",
		"TLDR_PLATFORM":        "Linux",
		"TLDR_LOG_QUERIES":     "true",
		"TLDR_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.1 ,fd00::/8",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPPort != 9000 || c.BasePath != "/tldr/" || c.Lang != "pt_BR" || c.Platform != "linux" || !c.LogQueries {
		t.Errorf("unexpected config: %+v", c)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.168.1.1/32"),
		netip.MustParsePrefix("fd00::/8"),
	}
	if len(c.TrustedProxies) != len(want) {
		t.Fatalf("proxies = %v", c.TrustedProxies)
	}
	for i := range want {
		if c.TrustedProxies[i] != want[i] {
			t.Errorf("proxy %d = %v, want %v", i, c.TrustedProxies[i], want[i])
		}
	}
}

func TestBasePath(t *testing.T) {
	for in, want := range map[string]string{
		"/":          "/",
		"/tldr":      "/tldr/",
		"/tldr/":     "/tldr/",
		"a/b":        "/a/b/",
		"/../../etc": "/etc/",
		"//double//": "/double/",
	} {
		c, err := FromEnv(env(map[string]string{"TLDR_BASE_PATH": in}))
		if err != nil || c.BasePath != want {
			t.Errorf("base path %q → %q (%v), want %q", in, c.BasePath, err, want)
		}
	}
}

func TestInvalid(t *testing.T) {
	for k, v := range map[string]string{
		"TLDR_HTTP_PORT":       "0",
		"TLDR_LANG":            "../en",
		"TLDR_PLATFORM":        "lin ux",
		"TLDR_LOG_QUERIES":     "maybe",
		"TLDR_TRUSTED_PROXIES": "not-an-ip",
		"TLDR_BASE_PATH":       "/a?b",
		"TLDR_SSH_PORT":        "8080",
		"TLDR_SSH_AUTH":        "password",
		"TLDR_SSH_MAX_PER_IP":  "0",
		"TLDR_UPDATE_INTERVAL": "5m",
		"TLDR_SOURCE_URL":      "ftp://mirror/tldr",
	} {
		if _, err := FromEnv(env(map[string]string{k: v})); err == nil {
			t.Errorf("%s=%q accepted", k, v)
		}
	}
	for _, port := range []string{"-1", "65536", "http"} {
		if _, err := FromEnv(env(map[string]string{"TLDR_HTTP_PORT": port})); err == nil {
			t.Errorf("port %q accepted", port)
		}
	}
}
