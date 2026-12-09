package main

import (
	"github.com/usamagulzar/liberationdpi/internal/icon"
	"os"
)

func main() {
	for _, n := range []int{16, 32, 48, 128} {
		_ = os.WriteFile("internal/extension/files/icons/icon"+itoa(n)+".png", icon.PNG(n, icon.Brand), 0o644)
	}
}
func itoa(n int) string {
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
