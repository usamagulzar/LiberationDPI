//go:build windows

// Package secret encrypts small secrets at rest. On Windows it uses DPAPI,
// so the WARP private key can only be decrypted by the same user account.
package secret

import (
	"errors"
	"unsafe"

	"github.com/usamagulzar/liberationdpi/internal/sysx"
)

var (
	crypt32       = sysx.SysDLL("crypt32.dll")
	kernel32      = sysx.SysDLL("kernel32.dll")
	procProtect   = crypt32.NewProc("CryptProtectData")
	procUnprotect = crypt32.NewProc("CryptUnprotectData")
	procLocalFree = kernel32.NewProc("LocalFree")
)

type blob struct {
	n uint32
	p *byte
}

func newBlob(b []byte) *blob {
	if len(b) == 0 {
		return &blob{}
	}
	return &blob{n: uint32(len(b)), p: &b[0]}
}

func (b *blob) bytes() []byte {
	out := make([]byte, b.n)
	copy(out, unsafe.Slice(b.p, b.n))
	return out
}

var entropy = []byte("LiberationDPI/warp/v1")

const uiForbidden = 0x1

// Protect encrypts data for the current user.
func Protect(data []byte) ([]byte, error) {
	var out blob
	r, _, err := procProtect.Call(uintptr(unsafe.Pointer(newBlob(data))), 0,
		uintptr(unsafe.Pointer(newBlob(entropy))), 0, 0, uiForbidden, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.p)))
	return out.bytes(), nil
}

// Unprotect decrypts data produced by Protect.
func Unprotect(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty secret")
	}
	var out blob
	r, _, err := procUnprotect.Call(uintptr(unsafe.Pointer(newBlob(data))), 0,
		uintptr(unsafe.Pointer(newBlob(entropy))), 0, 0, uiForbidden, uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(out.p)))
	return out.bytes(), nil
}
