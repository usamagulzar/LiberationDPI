// Package paths resolves where LiberationDPI keeps its data.
package paths

import (
	"os"
	"path/filepath"
	"runtime"
)

// Paths groups every on-disk location the app uses. All of it lives in a
// per-user folder (not C:\mihomo), so other accounts on the machine cannot
// read the WARP key or tamper with the binaries.
type Paths struct {
	Data      string // root data folder
	Core      string // mihomo working dir (config, providers, rule caches)
	CoreBin   string // mihomo executable
	Config    string // generated mihomo config
	Desync    string // GoodbyeDPI folder
	DesyncBin string // goodbyedpi executable
	Blacklist string // hosts handed to GoodbyeDPI
	Settings  string // settings.json
	Warp      string // encrypted WARP profile
	Lists     string // cached remote site lists
	UIProfile string // isolated browser profile for the app window
	UIURL     string // URL of the running instance (for single-instance hand-off)
	Log       string // app log file
}

// Resolve returns the paths for the current user, creating the folders.
func Resolve() (Paths, error) {
	var base string
	if runtime.GOOS == "windows" {
		base = os.Getenv("LOCALAPPDATA")
	}
	if base == "" {
		d, err := os.UserConfigDir()
		if err != nil {
			return Paths{}, err
		}
		base = d
	}
	return At(filepath.Join(base, "LiberationDPI"))
}

// At builds the layout under an explicit root (used by tests).
func At(root string) (Paths, error) {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	p := Paths{
		Data:      root,
		Core:      filepath.Join(root, "core"),
		Desync:    filepath.Join(root, "desync"),
		Lists:     filepath.Join(root, "lists"),
		UIProfile: filepath.Join(root, "ui-profile"),
	}
	p.CoreBin = filepath.Join(p.Core, "mihomo"+exe)
	p.Config = filepath.Join(p.Core, "config.yaml")
	p.DesyncBin = filepath.Join(p.Desync, "goodbyedpi"+exe)
	p.Blacklist = filepath.Join(p.Desync, "hosts.txt")
	p.Settings = filepath.Join(root, "settings.json")
	p.Warp = filepath.Join(root, "warp.bin")
	p.UIURL = filepath.Join(root, "ui.url")
	p.Log = filepath.Join(root, "liberationdpi.log")
	for _, d := range []string{p.Data, p.Core, p.Desync, p.Lists} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return Paths{}, err
		}
	}
	return p, nil
}

// WriteFileAtomic writes via a temp file + rename so a crash never leaves a
// half-written settings or config file behind.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
