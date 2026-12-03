// Package updater downloads, verifies and repacks tldr-pages releases.
//
// Upstream publishes tldr.zip (all languages) and tldr.sha256sums for each
// release. The zip is verified against the checksum file, then repacked into
// a deterministic .tar.gz without the duplicated pages.en/ tree, which is
// about a third of the zip's size and what tldr-server loads.
package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spikethedragon40k/tldr-docker/internal/pages"
)

const (
	// DefaultSource is where releases are downloaded from.
	DefaultSource = "https://github.com/tldr-pages/tldr/releases/latest/download"
	// ArchiveAsset is the release asset holding all pages.
	ArchiveAsset = "tldr.zip"
	// SumsAsset is the release asset holding SHA-256 checksums.
	SumsAsset = "tldr.sha256sums"

	maxArchiveSize = 128 << 20
	maxSumsSize    = 64 << 10
	maxEntrySize   = 256 << 10
	maxTotalSize   = 256 << 20
	maxEntries     = 200_000
)

// ReleaseURL returns the download base URL for a release tag ("" or
// "latest" for the latest release).
func ReleaseURL(tag string) string {
	if tag == "" || tag == "latest" {
		return DefaultSource
	}
	return "https://github.com/tldr-pages/tldr/releases/download/" + tag
}

// Release is a downloaded and verified pages archive.
type Release struct {
	Zip     []byte
	SHA256  string
	Version string // release tag, if known
	Source  string
}

var (
	tagRe     = regexp.MustCompile(`/releases/download/([^/]+)/`)
	versionRe = regexp.MustCompile(`^v[0-9]+(\.[0-9]+){0,3}$`)
)

// getter reads a release asset of at most limit bytes and returns it with
// the URL it was finally served from.
type getter func(name string, limit int64) ([]byte, string, error)

func newGetter(ctx context.Context, client *http.Client, source string) getter {
	if IsURL(source) {
		return func(name string, limit int64) ([]byte, string, error) {
			return getHTTP(ctx, client, strings.TrimSuffix(source, "/")+"/"+name, limit)
		}
	}
	return func(name string, limit int64) ([]byte, string, error) {
		return readLimited(filepath.Join(source, name), limit)
	}
}

// IsURL reports whether source is an http(s) URL rather than a directory.
func IsURL(source string) bool {
	return strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "http://")
}

// LatestSum downloads only the checksum file and returns the SHA-256 of the
// archive, so an unchanged release can be skipped cheaply.
func LatestSum(ctx context.Context, client *http.Client, source string) (string, error) {
	sums, _, err := newGetter(ctx, client, source)(SumsAsset, maxSumsSize)
	if err != nil {
		return "", err
	}
	return checksumFor(sums, ArchiveAsset)
}

// Fetch downloads the checksum file and the archive from source and verifies
// the archive. source is an http(s) base URL or a local directory holding
// both assets (for air-gapped builds).
func Fetch(ctx context.Context, client *http.Client, source string) (*Release, error) {
	get := newGetter(ctx, client, source)
	sums, _, err := get(SumsAsset, maxSumsSize)
	if err != nil {
		return nil, err
	}
	want, err := checksumFor(sums, ArchiveAsset)
	if err != nil {
		return nil, err
	}
	data, finalURL, err := get(ArchiveAsset, maxArchiveSize)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if got != want {
		return nil, fmt.Errorf("%s: checksum mismatch: got %s, want %s", ArchiveAsset, got, want)
	}
	rel := &Release{Zip: data, SHA256: got, Source: source}
	if m := tagRe.FindStringSubmatch(finalURL); m != nil {
		rel.Version = m[1]
	} else if v := path.Base(strings.TrimSuffix(source, "/")); versionRe.MatchString(v) {
		// A mirror laid out by release, such as https://mirror/tldr/v2.3.
		rel.Version = v
	}
	return rel, nil
}

// getHTTP downloads url, refusing bodies over limit. It returns the first
// redirect target (GitHub redirects "latest" to the tagged release URL).
func getHTTP(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, string, error) {
	c := *client
	first := ""
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if first == "" {
			first = req.URL.String()
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" && via[0].URL.Scheme == "https" {
			return errors.New("refusing redirect from https to http")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "tldr-server")
	resp, err := c.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	if resp.ContentLength > limit {
		return nil, "", fmt.Errorf("GET %s: too large (%d bytes)", url, resp.ContentLength)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", fmt.Errorf("GET %s: %w", url, err)
	}
	if int64(len(data)) > limit {
		return nil, "", fmt.Errorf("GET %s: too large", url)
	}
	if first == "" {
		first = url
	}
	return data, first, nil
}

func readLimited(p string, limit int64) ([]byte, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > limit {
		return nil, "", fmt.Errorf("%s: too large", p)
	}
	return data, p, nil
}

var hexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checksumFor finds the SHA-256 of name in a sha256sum-format file.
func checksumFor(sums []byte, name string) (string, error) {
	for _, line := range strings.Split(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == name {
			sum := strings.ToLower(fields[0])
			if !hexRe.MatchString(sum) {
				return "", fmt.Errorf("%s: malformed checksum for %s", SumsAsset, name)
			}
			return sum, nil
		}
	}
	return "", fmt.Errorf("%s: no checksum for %s", SumsAsset, name)
}

// Repack converts a verified tldr.zip into the deterministic .tar.gz that
// tldr-server loads, with info written as pages.MetadataFile. Only page files
// and LICENSE.md are kept; unsafe paths and oversized entries are rejected.
func Repack(zipData []byte, info pages.Info, w io.Writer) error {
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return err
	}
	if len(zr.File) > maxEntries {
		return fmt.Errorf("archive has too many entries (%d)", len(zr.File))
	}

	type file struct {
		name string
		zf   *zip.File
	}
	var files []file
	for _, zf := range zr.File {
		name := zf.Name
		if zf.FileInfo().IsDir() {
			continue
		}
		if !safePath(name) {
			return fmt.Errorf("unsafe path in archive: %q", name)
		}
		if strings.HasPrefix(name, "pages.en/") {
			continue // identical to pages/
		}
		if _, _, _, ok := pages.Classify(name); !ok && name != "LICENSE.md" {
			continue
		}
		if !zf.Mode().IsRegular() {
			return fmt.Errorf("not a regular file: %q", name)
		}
		if zf.UncompressedSize64 > maxEntrySize {
			return fmt.Errorf("entry too large: %q", name)
		}
		files = append(files, file{name, zf})
	}
	slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.name, b.name) })

	gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	write := func(name string, data []byte) error {
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(data)),
			ModTime:  time.Unix(0, 0),
			Format:   tar.FormatPAX,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}

	meta, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	if err := write(pages.MetadataFile, append(meta, '\n')); err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		rc, err := f.zf.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxEntrySize+1))
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		if len(data) > maxEntrySize {
			return fmt.Errorf("entry too large: %q", f.name)
		}
		if total += int64(len(data)); total > maxTotalSize {
			return errors.New("archive too large when uncompressed")
		}
		if err := write(f.name, data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func safePath(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, `\`) || name != path.Clean(name) {
		return false
	}
	return !slices.Contains(strings.Split(name, "/"), "..")
}
