//go:build windows

// Package sysx wraps the OS-specific bits: elevation, child-process
// lifetime, autostart, the app window and legacy cleanup.
package sysx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// SysDLL loads a DLL from System32 by absolute path (avoids DLL planting).
func SysDLL(name string) *syscall.LazyDLL {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return syscall.NewLazyDLL(filepath.Join(root, "System32", name))
}

var (
	kernel32 = SysDLL("kernel32.dll")
	shell32  = SysDLL("shell32.dll")

	procCreateMutexW             = kernel32.NewProc("CreateMutexW")
	procCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	procGetCurrentProcess        = kernel32.NewProc("GetCurrentProcess")
	procIsUserAnAdmin            = shell32.NewProc("IsUserAnAdmin")
	procShellExecuteW            = shell32.NewProc("ShellExecuteW")
)

const (
	createNoWindow          = 0x08000000
	createBreakawayFromJob  = 0x01000000
	createNewProcessGroup   = 0x00000200
	detachedProcess         = 0x00000008
	jobLimitKillOnJobClose  = 0x2000
	jobLimitBreakawayOK     = 0x0800
	jobObjectExtendedLimits = 9
)

// Supported reports whether TUN/desync/tray features exist on this OS.
const Supported = true

// HideWindow makes a child console program run without a window.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// Detach makes a child survive this process exiting (it leaves the job).
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | createBreakawayFromJob | createNewProcessGroup,
	}
}

// IsAdmin reports whether the process is elevated.
func IsAdmin() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}

// Elevate relaunches this executable through UAC with the given arguments.
func Elevate(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	params, _ := syscall.UTF16PtrFromString(joinArgs(args))
	dir, _ := syscall.UTF16PtrFromString(filepath.Dir(exe))
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)),
		uintptr(unsafe.Pointer(params)), uintptr(unsafe.Pointer(dir)), 1)
	if r <= 32 {
		return fmt.Errorf("elevation was refused (code %d)", r)
	}
	return nil
}

func joinArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = syscall.EscapeArg(a)
	}
	return strings.Join(q, " ")
}

var mutexHandle uintptr

// SingleInstance returns true if this is the first running instance.
func SingleInstance(name string) bool {
	n, _ := syscall.UTF16PtrFromString(`Local\` + name)
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(n)))
	if h == 0 {
		return false // access denied: another (elevated) instance owns it
	}
	if errno, ok := err.(syscall.Errno); ok && errno == 183 { // ERROR_ALREADY_EXISTS
		syscall.CloseHandle(syscall.Handle(h))
		return false
	}
	mutexHandle = h
	return true
}

type ioCounters struct{ a, b, c, d, e, f uint64 }

type basicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type extendedLimit struct {
	Basic                 basicLimit
	IO                    ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// JoinKillOnCloseJob puts this process in a job object that kills every
// child (mihomo, goodbyedpi, the app window) when the app exits or crashes,
// so no orphaned engine keeps running.
func JoinKillOnCloseJob() error {
	job, _, err := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return err
	}
	var info extendedLimit
	info.Basic.LimitFlags = jobLimitKillOnJobClose | jobLimitBreakawayOK
	r, _, err := procSetInformationJobObject.Call(job, jobObjectExtendedLimits,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r == 0 {
		return err
	}
	self, _, _ := procGetCurrentProcess.Call()
	r, _, err = procAssignProcessToJobObject.Call(job, self)
	if r == 0 {
		return err
	}
	return nil // handle intentionally kept open for the process lifetime
}

const taskName = "LiberationDPI"

// SetAutostart registers (or removes) a logon task that starts the app
// elevated without a UAC prompt, on battery too, with no time limit.
func SetAutostart(enable bool, exe string) error {
	if !enable {
		out, err := hidden("schtasks", "/Delete", "/TN", taskName, "/F").CombinedOutput()
		if err != nil && !strings.Contains(strings.ToLower(string(out)), "cannot find") {
			return fmt.Errorf("schtasks: %s", strings.TrimSpace(string(out)))
		}
		return nil
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	xml := fmt.Sprintf(taskXML, xmlEscape(u.Username), xmlEscape(u.Username), xmlEscape(exe), xmlEscape(filepath.Dir(exe)))
	tmp := filepath.Join(os.TempDir(), "liberationdpi-task.xml")
	if err := os.WriteFile(tmp, utf16File(xml), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	out, err := hidden("schtasks", "/Create", "/TN", taskName, "/XML", tmp, "/F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("schtasks: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// AutostartEnabled reports whether the logon task exists.
func AutostartEnabled() bool {
	return hidden("schtasks", "/Query", "/TN", taskName).Run() == nil
}

const taskXML = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Starts LiberationDPI at logon.</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId><Delay>PT10S</Delay></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Author"><Exec><Command>%s</Command><Arguments>--background</Arguments><WorkingDirectory>%s</WorkingDirectory></Exec></Actions>
</Task>`

func xmlEscape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func utf16File(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2+2*len(u))
	b[0], b[1] = 0xFF, 0xFE
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2+2*i:], c)
	}
	return b
}

func hidden(name string, args ...string) *exec.Cmd {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	full := filepath.Join(root, "System32", name+".exe")
	cmd := exec.Command(full, args...)
	HideWindow(cmd)
	return cmd
}

// OpenAppWindow shows the UI as a standalone app window (Edge/Chrome --app
// mode with its own isolated profile), falling back to the default browser.
func OpenAppWindow(url, profileDir string) error {
	for _, b := range browserCandidates() {
		if _, err := os.Stat(b); err != nil {
			continue
		}
		cmd := exec.Command(b, "--app="+url, "--user-data-dir="+profileDir,
			"--window-size=1120,780", "--no-first-run", "--no-default-browser-check",
			"--disable-features=Translate", "--disable-extensions")
		if err := cmd.Start(); err == nil {
			go cmd.Wait()
			return nil
		}
	}
	return hidden("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

func browserCandidates() []string {
	var out []string
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		out = append(out,
			filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
			filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
			filepath.Join(base, `BraveSoftware\Brave-Browser\Application\brave.exe`))
	}
	return out
}

// OpenFolder opens a folder in Explorer.
func OpenFolder(dir string) error {
	root := os.Getenv("SystemRoot")
	return exec.Command(filepath.Join(root, "explorer.exe"), dir).Start()
}

// Legacy (v1.x script) install locations.
const legacyDir = `C:\mihomo`

func legacyVBS() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Startup\LaunchMihomoTray.vbs`)
}

// LegacyInstalled reports whether the old PowerShell install is present.
func LegacyInstalled() bool {
	if _, err := os.Stat(filepath.Join(legacyDir, "TrayApp.ps1")); err == nil {
		return true
	}
	_, err := os.Stat(legacyVBS())
	return err == nil
}

// CleanupLegacy stops the v1.x tray + core and removes its files. The
// process filter is a fixed string: only the old script's processes match.
func CleanupLegacy() error {
	ps := `Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -eq 'C:\mihomo\mihomo.exe' -or ($_.CommandLine -and ($_.CommandLine -like '*\mihomo\TrayApp.ps1*' -or $_.CommandLine -like '*LaunchMihomoTray.vbs*')) } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`
	root := os.Getenv("SystemRoot")
	cmd := exec.Command(filepath.Join(root, `System32\WindowsPowerShell\v1.0\powershell.exe`),
		"-NoProfile", "-NonInteractive", "-Command", ps)
	HideWindow(cmd)
	_ = cmd.Run()
	var errs []error
	if err := os.Remove(legacyVBS()); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "TrayApp.ps1")); err == nil {
		if err := os.RemoveAll(legacyDir); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ScheduleDelete removes paths a few seconds after this process exits
// (an exe cannot delete itself while running).
func ScheduleDelete(targets []string) error {
	var parts []string
	parts = append(parts, "ping -n 4 127.0.0.1 >nul")
	for _, t := range targets {
		if strings.ContainsAny(t, "\"&|<>^%") {
			continue
		}
		parts = append(parts, fmt.Sprintf(`(if exist "%[1]s\*" (rmdir /s /q "%[1]s") else (del /f /q "%[1]s"))`, t))
	}
	root := os.Getenv("SystemRoot")
	cmd := exec.Command(filepath.Join(root, `System32\cmd.exe`))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CmdLine:       `/c "` + strings.Join(parts, " & ") + `"`,
		CreationFlags: createNoWindow | createBreakawayFromJob | detachedProcess,
	}
	return cmd.Start()
}

// StartMenuShortcut is where install.ps1 puts the shortcut.
func StartMenuShortcut() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\LiberationDPI.lnk`)
}

// ReleaseInstance frees the single-instance lock (before relaunching).
func ReleaseInstance() {
	if mutexHandle != 0 {
		syscall.CloseHandle(syscall.Handle(mutexHandle))
		mutexHandle = 0
	}
}

// Alert shows a blocking error dialog (the GUI build has no console).
func Alert(title, text string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	SysDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x10)
}

// OnBattery reports whether the computer runs on battery (not plugged in).
// Background probing and refreshes are skipped then.
func OnBattery() bool {
	var st struct {
		ACLineStatus        byte
		BatteryFlag         byte
		BatteryLifePercent  byte
		SystemStatusFlag    byte
		BatteryLifeTime     uint32
		BatteryFullLifeTime uint32
	}
	r, _, _ := SysDLL("kernel32.dll").NewProc("GetSystemPowerStatus").Call(uintptr(unsafe.Pointer(&st)))
	return r != 0 && st.ACLineStatus == 0
}
