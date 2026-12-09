//go:build windows

package tray

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/usamagulzar/liberationdpi/internal/icon"
	"github.com/usamagulzar/liberationdpi/internal/sysx"
)

// The Win32 message loop must stay on the main OS thread.
func init() { runtime.LockOSThread() }

var (
	user32   = sysx.SysDLL("user32.dll")
	shell32  = sysx.SysDLL("shell32.dll")
	kernel32 = sysx.SysDLL("kernel32.dll")

	pRegisterClassExW        = user32.NewProc("RegisterClassExW")
	pCreateWindowExW         = user32.NewProc("CreateWindowExW")
	pDefWindowProcW          = user32.NewProc("DefWindowProcW")
	pDestroyWindow           = user32.NewProc("DestroyWindow")
	pGetMessageW             = user32.NewProc("GetMessageW")
	pTranslateMessage        = user32.NewProc("TranslateMessage")
	pDispatchMessageW        = user32.NewProc("DispatchMessageW")
	pPostQuitMessage         = user32.NewProc("PostQuitMessage")
	pPostMessageW            = user32.NewProc("PostMessageW")
	pCreatePopupMenu         = user32.NewProc("CreatePopupMenu")
	pAppendMenuW             = user32.NewProc("AppendMenuW")
	pTrackPopupMenu          = user32.NewProc("TrackPopupMenu")
	pDestroyMenu             = user32.NewProc("DestroyMenu")
	pSetForegroundWindow     = user32.NewProc("SetForegroundWindow")
	pGetCursorPos            = user32.NewProc("GetCursorPos")
	pRegisterWindowMessageW  = user32.NewProc("RegisterWindowMessageW")
	pCreateIconFromResourceE = user32.NewProc("CreateIconFromResourceEx")
	pDestroyIcon             = user32.NewProc("DestroyIcon")
	pShellNotifyIconW        = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandleW        = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy   = 0x0002
	wmClose     = 0x0010
	wmNull      = 0x0000
	wmLButtonUp = 0x0202
	wmRButtonUp = 0x0205
	wmApp       = 0x8000
	wmTray      = wmApp + 1

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x01
	nifIcon    = 0x02
	nifTip     = 0x04
	nifInfo    = 0x10

	niifInfo    = 0x01
	niifWarning = 0x02

	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfPopup     = 0x0010
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNoNotify    = 0x0080
)

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct{ x, y int32 }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

var (
	mu             sync.Mutex
	hwnd           uintptr
	hIcon          uintptr
	handler        Handler
	current        = State{Color: icon.Grey, Tooltip: "LiberationDPI"}
	taskbarCreated uintptr
	wndProcCB      = syscall.NewCallback(wndProc)
)

func copyUTF16(dst []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func makeIcon(st State) uintptr {
	res := icon.IconResource(32, st.Color)
	h, _, _ := pCreateIconFromResourceE.Call(uintptr(unsafe.Pointer(&res[0])), uintptr(len(res)), 1, 0x00030000, 32, 32, 0)
	return h
}

func baseNID() notifyIconData {
	var n notifyIconData
	n.cbSize = uint32(unsafe.Sizeof(n))
	n.hWnd = hwnd
	n.uID = 1
	return n
}

func addIcon() {
	n := baseNID()
	n.uFlags = nifMessage | nifIcon | nifTip
	n.uCallbackMessage = wmTray
	n.hIcon = hIcon
	copyUTF16(n.szTip[:], current.Tooltip)
	pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&n)))
}

// Run creates the icon and blocks in the message loop until Quit.
func Run(h Handler) error {
	mu.Lock()
	handler = h
	mu.Unlock()
	inst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := syscall.UTF16PtrFromString("LiberationDPITray")
	wc := wndClassEx{lpfnWndProc: wndProcCB, hInstance: inst, lpszClassName: cls}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	title, _ := syscall.UTF16PtrFromString("LiberationDPI")
	w, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0, 0, 0, 0, 0, 0, 0, inst, 0)
	if w == 0 {
		return err
	}
	tc, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	taskbarCreated, _, _ = pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tc)))

	mu.Lock()
	hwnd = w
	hIcon = makeIcon(current)
	addIcon()
	mu.Unlock()

	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func wndProc(h, message, wParam, lParam uintptr) uintptr {
	switch {
	case message == wmTray:
		switch lParam & 0xFFFF {
		case wmRButtonUp:
			showMenu(h)
		case wmLButtonUp:
			if handler.OnOpen != nil {
				go handler.OnOpen()
			}
		}
		return 0
	case message == wmClose:
		pDestroyWindow.Call(h)
		return 0
	case message == wmDestroy:
		mu.Lock()
		n := baseNID()
		pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&n)))
		mu.Unlock()
		pPostQuitMessage.Call(0)
		return 0
	case taskbarCreated != 0 && message == taskbarCreated:
		mu.Lock()
		addIcon() // Explorer restarted
		mu.Unlock()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(h, message, wParam, lParam)
	return r
}

func buildMenu(items []Item) uintptr {
	m, _, _ := pCreatePopupMenu.Call()
	for _, it := range items {
		if it.Separator {
			pAppendMenuW.Call(m, mfSeparator, 0, 0)
			continue
		}
		label, _ := syscall.UTF16PtrFromString(it.Label)
		if len(it.Children) > 0 {
			sub := buildMenu(it.Children)
			pAppendMenuW.Call(m, mfPopup, sub, uintptr(unsafe.Pointer(label)))
			continue
		}
		flags := uintptr(mfString)
		if it.Checked {
			flags |= mfChecked
		}
		if it.Disabled {
			flags |= mfGrayed
		}
		pAppendMenuW.Call(m, flags, uintptr(it.ID), uintptr(unsafe.Pointer(label)))
	}
	return m
}

func showMenu(h uintptr) {
	if handler.Menu == nil {
		return
	}
	m := buildMenu(handler.Menu())
	defer pDestroyMenu.Call(m) // also destroys submenus
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(h)
	id, _, _ := pTrackPopupMenu.Call(m, tpmRightButton|tpmReturnCmd|tpmNoNotify,
		uintptr(pt.x), uintptr(pt.y), 0, h, 0)
	pPostMessageW.Call(h, wmNull, 0, 0)
	if id != 0 && handler.OnClick != nil {
		go handler.OnClick(int(id))
	}
}

// SetState updates the icon colour and tooltip.
func SetState(st State) {
	mu.Lock()
	defer mu.Unlock()
	if st == current {
		return
	}
	current = st
	if hwnd == 0 {
		return
	}
	old := hIcon
	hIcon = makeIcon(st)
	n := baseNID()
	n.uFlags = nifIcon | nifTip
	n.hIcon = hIcon
	copyUTF16(n.szTip[:], st.Tooltip)
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&n)))
	if old != 0 {
		pDestroyIcon.Call(old)
	}
}

// Notify shows a balloon / toast notification.
func Notify(title, text string, warn bool) {
	mu.Lock()
	defer mu.Unlock()
	if hwnd == 0 {
		return
	}
	n := baseNID()
	n.uFlags = nifInfo
	n.dwInfoFlags = niifInfo
	if warn {
		n.dwInfoFlags = niifWarning
	}
	copyUTF16(n.szInfoTitle[:], title)
	copyUTF16(n.szInfo[:], text)
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&n)))
}

// Quit removes the icon and ends Run.
func Quit() {
	mu.Lock()
	h := hwnd
	mu.Unlock()
	if h != 0 {
		pPostMessageW.Call(h, wmClose, 0, 0)
	}
}
