package config

import (
	"net/netip"
	"testing"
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
