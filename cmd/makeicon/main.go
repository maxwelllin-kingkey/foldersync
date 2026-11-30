// makeicon writes the app icon (internal/win.AppIcon) to an .ico file, for
// embedding in the executable at build time.
package main

import (
	"fmt"
	"os"

	"streaming-cdn-sync/internal/win"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Println("usage: makeicon <out.ico>")
		os.Exit(2)
	}
	if err := os.WriteFile(os.Args[1], win.AppIcon(false), 0o644); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
