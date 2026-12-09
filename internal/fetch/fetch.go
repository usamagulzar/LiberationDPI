// Package fetch downloads release assets from GitHub and verifies them
// against the SHA-256 digest GitHub publishes for each asset.
package fetch

import (
	"archive/zip"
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
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// UserAgent is sent with every request.
var UserAgent = "LiberationDPI"

const maxDownload = 300 << 20 // 300 MB hard cap

// Asset is one file attached to a GitHub release.
type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"` // "sha256:<hex>" on current GitHub
	Size   int64  `json:"size"`
}

// Release is a GitHub release.
type Release struct {
	Tag    string  `json:"tag_name"`
	Assets []Asset `json:"assets"`
}

// UnverifiedError means GitHub published no checksum for the asset and the
// user has not yet accepted its hash.
type UnverifiedError struct {
	Name   string
	SHA256 string
}

func (e *UnverifiedError) Error() string {
	return fmt.Sprintf("%s has no published checksum (SHA-256 %s); confirm it in the app to continue", e.Name, e.SHA256)
}

// Client returns an HTTP client. If proxyPort > 0 requests go through the
// local Mihomo HTTP port (used when GitHub itself is unreachable directly).
func Client(proxyPort int, timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if proxyPort > 0 {
		u := &urlProxy{port: proxyPort}
		tr.Proxy = u.proxy
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

// Latest returns the latest release of owner/repo.
func Latest(ctx context.Context, c *http.Client, repo string) (*Release, error) {
	url := "https://api.github.com/repos/" + repo + "/releases/latest"
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*5) * time.Second):
			}
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := c.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("GitHub API %s: HTTP %d", repo, resp.StatusCode)
			if resp.StatusCode == 404 {
				return nil, lastErr
			}
			continue
		}
		var r Release
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, err
		}
		return &r, nil
	}
	return nil, lastErr
}

// Pick returns the first asset whose name matches one of the patterns, in
// pattern priority order.
func (r *Release) Pick(patterns ...string) (Asset, bool) {
	for _, p := range patterns {
		re := regexp.MustCompile(p)
		for _, a := range r.Assets {
			if re.MatchString(a.Name) {
				return a, true
			}
		}
	}
	return Asset{}, false
}

// Download saves the asset to dst and verifies it. When GitHub publishes a
// digest it must match. When it does not, the file is accepted only if its
// hash equals trusted[a.Name]; otherwise an *UnverifiedError is returned and
// nothing is written.
func Download(ctx context.Context, c *http.Client, a Asset, dst string, trusted map[string]string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: HTTP %d", a.Name, resp.StatusCode)
	}
	part := dst + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload+1))
	f.Close()
	if err == nil && n > maxDownload {
		err = errors.New("download too large")
	}
	if err != nil {
		os.Remove(part)
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := Verify(a, sum, trusted); err != nil {
		os.Remove(part)
		return sum, err
	}
	if err := os.Rename(part, dst); err != nil {
		os.Remove(part)
		return sum, err
	}
	return sum, nil
}

// Verify checks a computed hash against the asset's published digest or the
// user-trusted hash.
func Verify(a Asset, sum string, trusted map[string]string) error {
	if want, ok := strings.CutPrefix(a.Digest, "sha256:"); ok {
		if !strings.EqualFold(want, sum) {
			return fmt.Errorf("checksum mismatch for %s: GitHub says %s, got %s", a.Name, want, sum)
		}
		return nil
	}
	if t := trusted[a.Name]; t != "" && strings.EqualFold(t, sum) {
		return nil
	}
	return &UnverifiedError{Name: a.Name, SHA256: sum}
}

// ExtractZip extracts the entries for which want returns a non-empty target
// name into dir. Entry paths are never used as output paths, so a malicious
// archive cannot write outside dir.
func ExtractZip(zipPath, dir string, want func(name string) string) (int, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	count := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		target := want(filepath.ToSlash(f.Name))
		if target == "" {
			continue
		}
		if filepath.Base(target) != target {
			return count, fmt.Errorf("bad target name %q", target)
		}
		if err := extractOne(f, filepath.Join(dir, target)); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func extractOne(f *zip.File, dst string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(rc, maxDownload))
	out.Close()
	if err != nil {
		os.Remove(dst + ".part")
		return err
	}
	return os.Rename(dst+".part", dst)
}

// Gunzip decompresses src (a single gzipped file) to dst.
func Gunzip(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(gz, maxDownload))
	out.Close()
	if err != nil {
		os.Remove(dst + ".part")
		return err
	}
	return os.Rename(dst+".part", dst)
}

// GetText fetches a small text resource (site lists).
func GetText(ctx context.Context, c *http.Client, url string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	return string(b), err
}

// CompareVersions compares "v1.2.3"-style versions: -1, 0 or 1.
func CompareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func versionParts(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	var out [3]int
	for i, p := range strings.SplitN(v, ".", 3) {
		n := 0
		for _, ch := range p {
			if ch < '0' || ch > '9' {
				break
			}
			n = n*10 + int(ch-'0')
		}
		out[i] = n
	}
	return out
}
