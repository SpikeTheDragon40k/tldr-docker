package updater

import (
	"bytes"
	"testing"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

// FuzzRepack feeds arbitrary zips to Repack; the result, if any, must load.
func FuzzRepack(f *testing.F) {
	f.Add(makeZip(&testing.T{}, sample))
	f.Add(makeZip(&testing.T{}, map[string]string{"../x.md": "x", "pages/common/a.md": "# a"}))
	f.Fuzz(func(t *testing.T, z []byte) {
		var buf bytes.Buffer
		if err := Repack(z, pages.Info{Version: "v1"}, &buf); err != nil {
			return
		}
		if buf.Len() > 64<<20 {
			t.Fatalf("output %d bytes", buf.Len())
		}
		pages.LoadArchive(bytes.NewReader(buf.Bytes()))
	})
}

func FuzzChecksumFor(f *testing.F) {
	f.Add([]byte("abc  tldr.zip\n"))
	f.Fuzz(func(t *testing.T, sums []byte) {
		if s, err := checksumFor(sums, ArchiveAsset); err == nil && !hexRe.MatchString(s) {
			t.Fatalf("bad checksum %q", s)
		}
	})
}
