package pages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const fixtures = "../../testdata/pages"

func loadFixtures(t *testing.T) *Store {
	t.Helper()
	s, err := Load(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLoadFixtures(t *testing.T) {
	s := loadFixtures(t)
	if got := s.Info().Version; got != "v0.0-test" {
		t.Errorf("version = %q", got)
	}
	wantNames := []string{"apt", "evil", "git-commit", "gzip", "open", "tar"}
	if !reflect.DeepEqual(s.Names(), wantNames) {
		t.Errorf("names = %v", s.Names())
	}
	if want := []string{"en", "ar", "it", "pt_BR"}; !reflect.DeepEqual(s.Languages(), want) {
		t.Errorf("languages = %v", s.Languages())
	}
	if want := []string{"common", "linux", "osx", "windows"}; !reflect.DeepEqual(s.Platforms(), want) {
		t.Errorf("platforms = %v", s.Platforms())
	}
	// pages.en/ duplicates pages/ and must not replace it or be counted twice.
	if s.PageCount() != 11 {
		t.Errorf("page count = %d, want 11", s.PageCount())
	}
	r, _ := s.Resolve("tar", "common", "en")
	if r.Page.Summary() != "Archiving utility." {
		t.Errorf("pages.en/ overrode pages/: %q", r.Page.Summary())
	}
}

func TestResolve(t *testing.T) {
	s := loadFixtures(t)
	tests := []struct {
		name, platform, lang string
		wantPlatform         string
		wantLang             string
		platformFallback     bool
		langFallback         bool
	}{
		{"tar", "", "en", "common", "en", false, false},
		{"tar", "linux", "en", "linux", "en", false, false},
		{"tar", "osx", "en", "common", "en", false, false},
		{"apt", "", "en", "linux", "en", false, false},
		{"apt", "osx", "en", "linux", "en", true, false},
		{"open", "", "en", "osx", "en", false, false},
		{"open", "windows", "en", "windows", "en", false, false},
		{"tar", "", "it", "common", "it", false, false},
		{"tar", "linux", "it", "common", "it", false, false},
		{"tar", "", "de", "common", "en", false, true},
		{"gzip", "", "pt_BR", "common", "pt_BR", false, false},
		{"gzip", "", "pt_PT", "common", "en", false, true},
		{"Git Commit", "", "en", "common", "en", false, false},
	}
	for _, tt := range tests {
		r, ok := s.Resolve(tt.name, tt.platform, tt.lang)
		if !ok {
			t.Errorf("Resolve(%q, %q, %q): not found", tt.name, tt.platform, tt.lang)
			continue
		}
		if r.Platform != tt.wantPlatform || r.Lang != tt.wantLang ||
			r.PlatformFallback() != tt.platformFallback || r.LangFallback() != tt.langFallback {
			t.Errorf("Resolve(%q, %q, %q) = %s/%s (fallback platform=%v lang=%v)",
				tt.name, tt.platform, tt.lang, r.Platform, r.Lang, r.PlatformFallback(), r.LangFallback())
		}
	}
	if _, ok := s.Resolve("nope", "", "en"); ok {
		t.Error("found a missing page")
	}
}

func TestCommandLanguagesAndPlatforms(t *testing.T) {
	s := loadFixtures(t)
	if got := s.CommandLanguages("gzip", "common"); !reflect.DeepEqual(got, []string{"en", "ar", "pt_BR"}) {
		t.Errorf("languages = %v", got)
	}
	if got := s.CommandPlatforms("tar"); !reflect.DeepEqual(got, []string{"common", "linux"}) {
		t.Errorf("platforms = %v", got)
	}
	if got := s.Summary("tar", "it"); got != "Utility di archiviazione." {
		t.Errorf("summary = %q", got)
	}
}

func TestSearch(t *testing.T) {
	s := loadFixtures(t)
	tests := map[string][]string{
		"tar":        {"tar"},
		"g":          {"gzip", "git-commit"},
		"ev":         {"evil"},
		"git commit": {"git-commit"},
		"gzp":        {"gzip"},
		"zzz":        nil,
		"":           nil,
	}
	for q, want := range tests {
		if got := s.Search(q, 10); !reflect.DeepEqual(got, want) {
			t.Errorf("Search(%q) = %v, want %v", q, got, want)
		}
	}
	if got := s.Search("a", 1); len(got) != 1 {
		t.Errorf("limit not applied: %v", got)
	}
}

func writeTarGz(t *testing.T, files map[string]string, extra func(*tar.Writer)) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: int64(len(body))})
		tw.Write([]byte(body))
	}
	if extra != nil {
		extra(tw)
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "pages.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadTarGz(t *testing.T) {
	p := writeTarGz(t, map[string]string{
		"pages/common/ls.md":     "# ls\n\n> List.\n",
		"pages.fr/common/ls.md":  "# ls\n\n> Lister.\n",
		"pages/common/../x.md":   "# x\n",
		"other/file.txt":         "ignored",
		"pages.BAD/common/ls.md": "# ls\n",
	}, func(tw *tar.Writer) {
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: "pages/common/link.md", Linkname: "/etc/passwd"})
	})
	_, err := Load(p)
	if err == nil {
		t.Fatal("archive with a .. path loaded")
	}

	p = writeTarGz(t, map[string]string{
		"pages/common/ls.md":    "# ls\n\n> List.\n",
		"pages.fr/common/ls.md": "# ls\n\n> Lister.\n",
		"other/file.txt":        "ignored",
	}, func(tw *tar.Writer) {
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: "pages/common/link.md", Linkname: "/etc/passwd"})
	})
	s, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.Has("link") || s.PageCount() != 2 {
		t.Errorf("unexpected pages: %v (%d)", s.Names(), s.PageCount())
	}
}

func TestLoadLimits(t *testing.T) {
	big := string(bytes.Repeat([]byte("a"), maxPageSize+1))
	if _, err := Load(writeTarGz(t, map[string]string{"pages/common/big.md": big}, nil)); err == nil {
		t.Error("oversized page loaded")
	}
	if _, err := Load(writeTarGz(t, map[string]string{"README": "x"}, nil)); err == nil {
		t.Error("archive without pages loaded")
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing file loaded")
	}
}

func TestClassify(t *testing.T) {
	tests := map[string]bool{
		"pages/common/tar.md":      true,
		"pages.pt_BR/linux/apt.md": true,
		"pages/common/[.md":        true,
		"pages/common/..md":        true,
		"pages/common/tar.txt":     false,
		"pages/Common/tar.md":      false,
		"pages.x/common/tar.md":    false,
		"pages/common/sub/tar.md":  false,
		"pages/common/a b.md":      false,
		"pages/common/\x1b[31m.md": false,
	}
	for in, want := range tests {
		if _, _, _, ok := Classify(in); ok != want {
			t.Errorf("Classify(%q) = %v, want %v", in, ok, want)
		}
	}
}
