// Package release finds and installs published Xbox Audio Bridge builds.
package release

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	releaseURL   = "https://github.com/Zhaoyikaiii/xbox-audio-bridge/releases"
	archiveLimit = 64 << 20
	binaryLimit  = 64 << 20
)

var tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func parseTag(tag string) ([3]uint64, error) {
	var version [3]uint64
	match := tagPattern.FindStringSubmatch(tag)
	if match == nil {
		return version, fmt.Errorf("expected a release tag like v0.2.0, got %q", tag)
	}
	for i, part := range match[1:] {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return version, fmt.Errorf("invalid release tag %q: %w", tag, err)
		}
		version[i] = n
	}
	return version, nil
}

type Client struct {
	http *http.Client
}

func NewClient() Client {
	return Client{http: &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if strings.HasSuffix(via[0].URL.Path, "/releases/latest") {
				return http.ErrUseLastResponse
			}
			if len(via) >= 5 || req.URL.Scheme != "https" ||
				(req.URL.Host != "github.com" && req.URL.Host != "release-assets.githubusercontent.com") {
				return errors.New("unexpected release download redirect")
			}
			return nil
		},
	}}
}

func (c Client) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return c.http.Do(req)
}

// Available returns the latest stable tag and whether it is newer than current.
func (c Client) Available(ctx context.Context, current string) (string, bool, error) {
	var installed [3]uint64
	if current != "dev" {
		var err error
		installed, err = parseTag(current)
		if err != nil {
			return "", false, err
		}
	}
	resp, err := c.get(ctx, releaseURL+"/latest")
	if err != nil {
		return "", false, fmt.Errorf("find latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		return "", false, fmt.Errorf("find latest release: HTTP %d", resp.StatusCode)
	}
	location, err := resp.Location()
	if err != nil {
		return "", false, fmt.Errorf("find latest release: %w", err)
	}
	tag, ok := strings.CutPrefix(location.String(), releaseURL+"/tag/")
	if !ok {
		return "", false, errors.New("unexpected latest release redirect")
	}
	version, err := parseTag(tag)
	if err != nil {
		return "", false, err
	}
	return tag, current == "dev" || slices.Compare(version[:], installed[:]) > 0, nil
}

type build struct {
	archive string
	files   []string
}

func target(goos, arch string) (build, error) {
	switch {
	case goos == "windows" && arch == "amd64":
		return build{"xbox-audio-bridge-windows-amd64.zip", []string{"xbox-audio-bridge.exe", "xbox-audio-bridge-tray.exe"}}, nil
	case goos == "darwin" && (arch == "arm64" || arch == "amd64"):
		return build{"xbox-audio-bridge-macos-" + arch + ".tar.gz", []string{"xbox-audio-bridge"}}, nil
	default:
		return build{}, fmt.Errorf("no published build for %s/%s", goos, arch)
	}
}

func (c Client) asset(ctx context.Context, tag, name string, limit int64) ([]byte, error) {
	resp, err := c.get(ctx, releaseURL+"/download/"+tag+"/"+name)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", name, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s exceeds the download size limit", name)
	}
	return data, nil
}

func verifyChecksum(manifest, data []byte, filename string) error {
	found := false
	sum := sha256.Sum256(data)
	for line := range strings.Lines(string(manifest)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != filename {
			continue
		}
		if found || !strings.EqualFold(fields[0], hex.EncodeToString(sum[:])) {
			return fmt.Errorf("invalid SHA-256 checksum for %s", filename)
		}
		found = true
	}
	if !found {
		return fmt.Errorf("missing SHA-256 checksum for %s", filename)
	}
	return nil
}

// Update applies the latest release to the directory containing the CLI.
func (c Client) Update(ctx context.Context, executable, current string) (string, bool, error) {
	dir := filepath.Dir(executable)
	build, err := target(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", false, err
	}
	if !strings.EqualFold(filepath.Base(executable), build.files[0]) {
		return "", false, fmt.Errorf("rename this executable to %s before updating", build.files[0])
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".xbox-audio-bridge-update.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", false, fmt.Errorf("open update lock: %w", err)
	}
	defer lock.Close()
	if err := lockFile(lock); err != nil {
		return "", false, fmt.Errorf("lock installation for update: %w", err)
	}

	tag, newer, err := c.Available(ctx, current)
	if err != nil || !newer {
		return tag, false, err
	}
	manifest, err := c.asset(ctx, tag, "SHA256SUMS", 64<<10)
	if err != nil {
		return tag, false, err
	}
	data, err := c.asset(ctx, tag, build.archive, archiveLimit)
	if err != nil {
		return tag, false, err
	}
	if err := verifyChecksum(manifest, data, build.archive); err != nil {
		return tag, false, err
	}
	stage, err := os.MkdirTemp(dir, ".xbox-audio-bridge-update-")
	if err != nil {
		return tag, false, err
	}
	defer os.RemoveAll(stage)
	if err := build.unpack(data, stage); err != nil {
		return tag, false, fmt.Errorf("unpack %s: %w", build.archive, err)
	}
	if err := ctx.Err(); err != nil {
		return tag, false, err
	}
	if err := replace(stage, dir, build.files); err != nil {
		return tag, false, fmt.Errorf("replace program files: %w", err)
	}
	return tag, true, nil
}

func (b build) unpack(data []byte, dir string) error {
	if strings.HasSuffix(b.archive, ".zip") {
		r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		for _, f := range r.File {
			if !slices.Contains(b.files, f.Name) {
				continue
			}
			if !f.Mode().IsRegular() || f.UncompressedSize64 > binaryLimit {
				return fmt.Errorf("invalid executable entry %q", f.Name)
			}
			entry, err := f.Open()
			if err != nil {
				return err
			}
			err = writeBinary(dir, f.Name, entry)
			entry.Close()
			if err != nil {
				return err
			}
		}
	} else {
		z, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		defer z.Close()
		r := tar.NewReader(io.LimitReader(z, binaryLimit+(1<<20)))
		for {
			header, err := r.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			if !slices.Contains(b.files, header.Name) {
				continue
			}
			if !header.FileInfo().Mode().IsRegular() || header.Size > binaryLimit {
				return fmt.Errorf("invalid executable entry %q", header.Name)
			}
			if err := writeBinary(dir, header.Name, r); err != nil {
				return err
			}
		}
	}
	for _, name := range b.files {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("verify extracted %s: %w", name, err)
		}
	}
	return nil
}

func writeBinary(dir, name string, reader io.Reader) error {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(reader, binaryLimit+1))
	if n == 0 || n > binaryLimit {
		err = fmt.Errorf("invalid executable size for %s", name)
	}
	return errors.Join(err, f.Close())
}
