package pages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func tarGz(files map[string]string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for n, b := range files {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write([]byte(b))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// FuzzLoadArchive feeds arbitrary archives to the loader: it must reject
// or load them without panicking, and loaded names must be safe.
func FuzzLoadArchive(f *testing.F) {
	f.Add(tarGz(map[string]string{"pages/common/tar.md": "# tar\n\n> A.\n", "pages.it/linux/ls.md": "# ls\n"}))
	f.Add(tarGz(map[string]string{"../etc/passwd.md": "x", "pages/common/..md": "# .\n", "pages/a/b/c.md": "x"}))
	f.Add([]byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0xff})
	f.Fuzz(func(t *testing.T, data []byte) {
		st, err := LoadArchive(bytes.NewReader(data))
		if err != nil {
			return
		}
		for _, n := range st.Names() {
			if !validName(n) {
				t.Fatalf("unsafe name loaded: %q", n)
			}
			ok := false
			for _, p := range st.CommandPlatforms(n) {
				for _, l := range st.CommandLanguages(n, p) {
					if r, found := st.Resolve(n, p, l); found && r.Page != nil {
						ok = true
					}
				}
			}
			if !ok {
				t.Fatalf("listed name %q does not resolve", n)
			}
		}
	})
}

// FuzzSearch runs arbitrary queries against the fixture pages.
func FuzzSearch(f *testing.F) {
	st, err := Load("../../testdata/pages")
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range []string{"tar", "", "g c", "\x00", "ü", "....", "a*b?"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, q string) {
		res := st.Search(q, 50)
		if len(res) > 50 {
			t.Fatalf("%d results", len(res))
		}
		for _, n := range res {
			if !st.Has(n) {
				t.Fatalf("result %q not a page", n)
			}
		}
		st.Resolve(NormalizeName(q), "", "en")
	})
}
