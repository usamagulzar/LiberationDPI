// Package update checks for and installs new LiberationDPI releases.
package update

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/usamagulzar/liberationdpi/internal/fetch"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
)

// Repo is this app's repository.
const Repo = "usamagulzar/LiberationDPI"

// AssetName is the release file for this platform.
func AssetName() string {
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return fmt.Sprintf("LiberationDPI-%s-%s%s", runtime.GOOS, runtime.GOARCH, ext)
}

// Info describes an available update.
type Info struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	asset     fetch.Asset
}

// Check looks up the latest release.
func Check(ctx context.Context, c *http.Client, current string) (*Info, error) {
	rel, err := fetch.Latest(ctx, c, Repo)
	if err != nil {
		return nil, err
	}
	info := &Info{Current: current, Latest: rel.Tag}
	a, ok := rel.Pick(`^` + AssetName() + `$`)
	if !ok {
		return info, nil
	}
	info.asset = a
	info.Available = current != "dev" && fetch.CompareVersions(current, rel.Tag) < 0
	return info, nil
}

// Apply downloads the new build (its GitHub digest must match), swaps it in
// for the running executable and starts it. The caller should then exit.
func Apply(ctx context.Context, c *http.Client, info *Info) error {
	if info == nil || !info.Available || info.asset.URL == "" {
		return errors.New("no update available")
	}
	if info.asset.Digest == "" {
		return errors.New("release has no published checksum; refusing to self-update")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	newPath := exe + ".new"
	if _, err := fetch.Download(ctx, c, info.asset, newPath, nil); err != nil {
		return err
	}
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil { // allowed on a running exe
		os.Remove(newPath)
		return err
	}
	if err := os.Rename(newPath, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	cmd := exec.Command(exe, "--after-update")
	sysx.Detach(cmd)
	if err := cmd.Start(); err != nil {
		_ = os.Rename(exe, newPath)
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// Cleanup removes the previous executable left by Apply.
func Cleanup() {
	if exe, err := os.Executable(); err == nil {
		_ = os.Remove(exe + ".old")
	}
}
