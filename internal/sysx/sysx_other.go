//go:build !windows

package sysx

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// Supported reports whether TUN/desync/tray features exist on this OS.
const Supported = false

var errUnsupported = errors.New("not supported on " + runtime.GOOS)

func HideWindow(cmd *exec.Cmd) {}

func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func IsAdmin() bool { return os.Geteuid() == 0 }

func Elevate(args []string) error { return errUnsupported }

func SingleInstance(name string) bool { return true }

func JoinKillOnCloseJob() error { return nil }

func SetAutostart(enable bool, exe string) error {
	if enable {
		return errUnsupported
	}
	return nil
}

func AutostartEnabled() bool { return false }

// OpenAppWindow opens the UI in the default browser.
func OpenAppWindow(url, profileDir string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Start()
	}
	return exec.Command("xdg-open", url).Start()
}

func OpenFolder(dir string) error { return OpenAppWindow(dir, "") }

func LegacyInstalled() bool { return false }

func CleanupLegacy() error { return nil }

func ScheduleDelete(targets []string) error {
	for _, t := range targets {
		_ = os.RemoveAll(t)
	}
	return nil
}

func StartMenuShortcut() string { return "" }

func ReleaseInstance() {}

func Alert(title, text string) {}

// OnBattery is always false off Windows.
func OnBattery() bool { return false }
