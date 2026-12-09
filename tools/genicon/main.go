// Command genicon writes the app icon PNG used for the Windows exe resource.
//
//	go run ./tools/genicon assets/icon.png
package main

import (
	"os"

	"github.com/usamagulzar/liberationdpi/internal/icon"
)

func main() {
	out := "assets/icon.png"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	if err := os.WriteFile(out, icon.PNG(256, icon.Brand), 0o644); err != nil {
		panic(err)
	}
}
