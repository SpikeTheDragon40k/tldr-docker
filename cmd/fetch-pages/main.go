// Command fetch-pages downloads a tldr-pages release, verifies its checksum
// and writes the pages archive tldr-server loads. It runs at image build time
// and is not part of the runtime image.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
	"github.com/spikethedragon40k/tldr-docker/internal/updater"
)

func main() {
	release := flag.String("release", "latest", "tldr-pages release tag to download from GitHub")
	source := flag.String("source", "", "base URL or local directory holding tldr.zip and tldr.sha256sums (overrides -release)")
	version := flag.String("version", "", "pages version to record (default: detected release tag)")
	out := flag.String("out", "pages.tar.gz", "output file")
	flag.Parse()

	if err := run(*release, *source, *version, *out); err != nil {
		fmt.Fprintln(os.Stderr, "fetch-pages:", err)
		os.Exit(1)
	}
}

func run(release, source, version, out string) error {
	if source == "" {
		source = updater.ReleaseURL(release)
	}
	if version == "" && release != "latest" {
		version = release
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	rel, err := updater.Fetch(ctx, &http.Client{Timeout: 5 * time.Minute}, source)
	if err != nil {
		return err
	}
	if version == "" {
		version = rel.Version
	}
	if version == "" {
		version = "unknown"
	}
	info := pages.Info{
		Version:   version,
		UpdatedAt: time.Now().UTC().Truncate(time.Second),
		SHA256:    rel.SHA256,
		Source:    rel.Source,
	}
	var buf bytes.Buffer
	if err := updater.Repack(rel.Zip, info, &buf); err != nil {
		return err
	}

	// Write atomically so a failed run never leaves a truncated archive.
	tmp, err := os.CreateTemp(filepath.Dir(out), ".pages-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), out); err != nil {
		return err
	}
	fmt.Printf("pages %s (sha256 %s) → %s (%d bytes)\n", version, rel.SHA256, out, buf.Len())
	return nil
}
