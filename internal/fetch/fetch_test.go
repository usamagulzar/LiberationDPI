package fetch

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestVerify(t *testing.T) {
	sum := "abcd"
	if err := Verify(Asset{Name: "a", Digest: "sha256:ABCD"}, sum, nil); err != nil {
		t.Error(err)
	}
	if err := Verify(Asset{Name: "a", Digest: "sha256:ffff"}, sum, nil); err == nil {
		t.Error("mismatch must fail")
	}
	var uv *UnverifiedError
	if err := Verify(Asset{Name: "a"}, sum, nil); !errors.As(err, &uv) || uv.SHA256 != sum {
		t.Errorf("missing digest must be UnverifiedError, got %v", err)
	}
	if err := Verify(Asset{Name: "a"}, sum, map[string]string{"a": "abcd"}); err != nil {
		t.Error("trusted hash must pass")
	}
	if err := Verify(Asset{Name: "a"}, sum, map[string]string{"b": "abcd"}); err == nil {
		t.Error("trust is per asset name")
	}
}

func TestDownloadChecksDigest(t *testing.T) {
	body := []byte("binary payload")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	h := sha256.Sum256(body)
	good := Asset{Name: "x", URL: srv.URL, Digest: "sha256:" + hex.EncodeToString(h[:])}
	dst := filepath.Join(t.TempDir(), "x")
	if _, err := Download(context.Background(), srv.Client(), good, dst, nil); err != nil {
		t.Fatal(err)
	}
	bad := good
	bad.Digest = "sha256:" + hex.EncodeToString(make([]byte, 32))
	dst2 := filepath.Join(t.TempDir(), "y")
	if _, err := Download(context.Background(), srv.Client(), bad, dst2, nil); err == nil {
		t.Fatal("tampered download accepted")
	}
	if _, err := os.Stat(dst2); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected file must not be left on disk")
	}
}

func TestExtractZipIgnoresEntryPaths(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "a.zip")
	f, _ := os.Create(zp)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../../evil.exe")
	w.Write([]byte("x"))
	w, _ = zw.Create("x86_64/goodbyedpi.exe")
	w.Write([]byte("gd"))
	zw.Close()
	f.Close()
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o700)
	n, err := ExtractZip(zp, out, func(name string) string {
		if name == "x86_64/goodbyedpi.exe" {
			return "goodbyedpi.exe"
		}
		return ""
	})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "..", "evil.exe")); err == nil {
		t.Fatal("zip slip")
	}
	if _, err := ExtractZip(zp, out, func(string) string { return "../x" }); err == nil {
		t.Fatal("target names with separators must be rejected")
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"v1.2.3", "v1.2.3", 0}, {"v1.2.3", "v1.10.0", -1}, {"2.0.0", "v1.9.9", 1}, {"v1.19.17-alpha", "v1.19.17", 0}, {"dev", "v0.0.1", -1}}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPick(t *testing.T) {
	r := Release{Assets: []Asset{{Name: "mihomo-windows-amd64-v1.19.0.zip"}, {Name: "mihomo-windows-amd64-compatible-v1.19.0.zip"}, {Name: "mihomo-windows-amd64-compatible-go120-v1.19.0.zip"}}}
	a, ok := r.Pick(`^mihomo-windows-amd64-compatible-v[0-9.]+\.zip$`, `^mihomo-windows-amd64-v[0-9.]+\.zip$`)
	if !ok || a.Name != "mihomo-windows-amd64-compatible-v1.19.0.zip" {
		t.Errorf("picked %q", a.Name)
	}
}
