//go:build !windows

// Package secret: on non-Windows systems the file itself is created 0600 in
// the user's config folder; no OS keystore is used.
package secret

func Protect(data []byte) ([]byte, error)   { return data, nil }
func Unprotect(data []byte) ([]byte, error) { return data, nil }
