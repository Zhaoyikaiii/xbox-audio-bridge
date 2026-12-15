package release

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestReleaseTagComparison(t *testing.T) {
	c := Client{http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": {releaseURL + "/tag/v0.10.0"}},
				Body:       http.NoBody,
				Request:    req,
			}, nil
		}),
	}}
	for _, tc := range []struct {
		current string
		newer   bool
	}{{"v0.9.9", true}, {"v0.10.0", false}, {"v1.0.0", false}, {"dev", true}} {
		tag, newer, err := c.Available(t.Context(), tc.current)
		if err != nil || tag != "v0.10.0" || newer != tc.newer {
			t.Errorf("%s: got %q, newer=%t, err=%v", tc.current, tag, newer, err)
		}
	}
	if _, _, err := c.Available(t.Context(), "v0.0.0-beta.1"); err == nil {
		t.Fatal("accepted an invalid stable release tag")
	}
}

func TestUpdateVerifiesBeforeReplacing(t *testing.T) {
	build, err := target(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	for _, name := range build.files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old "+name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	archive := testArchive(t, build, build.files)
	partial := testArchive(t, build, nil)
	wrongChecksum := true
	c := Client{http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Request: req}
			switch {
			case strings.HasSuffix(req.URL.Path, "/latest"):
				resp.StatusCode = http.StatusFound
				resp.Header.Set("Location", releaseURL+"/tag/v0.2.0")
				resp.Body = http.NoBody
			case strings.HasSuffix(req.URL.Path, "/SHA256SUMS"):
				sum := sha256.Sum256(archive)
				if wrongChecksum {
					sum[0] ^= 1
				}
				resp.Body = io.NopCloser(strings.NewReader(fmt.Sprintf("%x  %s\n", sum, build.archive)))
			case strings.HasSuffix(req.URL.Path, "/"+build.archive):
				resp.Body = io.NopCloser(bytes.NewReader(archive))
			default:
				t.Fatalf("unexpected URL %s", req.URL)
			}
			return resp, nil
		}),
	}}
	exe := filepath.Join(dir, build.files[0])
	if _, installed, err := c.Update(t.Context(), exe, "v0.1.0"); err == nil || installed {
		t.Fatalf("installed with a bad checksum: %t %v", installed, err)
	}
	wrongChecksum = false
	complete := archive
	archive = partial
	if _, installed, err := c.Update(t.Context(), exe, "v0.1.0"); err == nil || installed {
		t.Fatalf("installed an incomplete package: %t %v", installed, err)
	}
	checkFiles := func(prefix string) {
		t.Helper()
		for _, name := range build.files {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(data) != prefix+name {
				t.Fatalf("%s: got %q, err=%v", name, data, err)
			}
		}
	}
	checkFiles("old ")
	archive = complete
	if tag, installed, err := c.Update(t.Context(), exe, "v0.1.0"); err != nil || !installed || tag != "v0.2.0" {
		t.Fatalf("update: got %q, installed=%t, err=%v", tag, installed, err)
	}
	checkFiles("new ")
}

func testArchive(t *testing.T, build build, names []string) []byte {
	t.Helper()
	var data bytes.Buffer
	if strings.HasSuffix(build.archive, ".zip") {
		w := zip.NewWriter(&data)
		for _, name := range names {
			file, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(file, "new "+name); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		z := gzip.NewWriter(&data)
		w := tar.NewWriter(z)
		for _, name := range names {
			content := "new " + name
			if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(content))}); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, content); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return data.Bytes()
}
