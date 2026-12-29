// Package extension carries the companion browser extension inside the app,
// so "Install extension" can unpack it for Chrome, Edge or Brave.
package extension

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed all:files
var files embed.FS

// Extract writes the Chrome/Edge/Brave extension into dir (replacing older
// copies of its files).
func Extract(dir string) error { return extract(dir, "manifest.json") }

// ExtractFirefox writes the Firefox variant, which differs only in its manifest.
func ExtractFirefox(dir string) error { return extract(dir, "manifest.firefox.json") }

func extract(dir, manifest string) error {
	return fs.WalkDir(files, "files", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("files", p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o755)
		}
		switch rel {
		case manifest:
			rel = "manifest.json"
		case "manifest.json", "manifest.firefox.json":
			return nil
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, rel), b, 0o644)
	})
}
