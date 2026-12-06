// makemacapp writes the Mac download at build time: a zip of FolderSync.app
// holding one program for Apple silicon and Intel Macs (internal/macapp).
//
//	go run ./cmd/makemacapp <out.zip> <version> <icon.icns> <program>...
//	go run ./cmd/makemacapp --background <out.png>   (the disk image window's picture)
package main

import (
	"fmt"
	"os"

	"streaming-cdn-sync/internal/macapp"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--background" {
		if err := os.WriteFile(os.Args[2], macapp.Background(), 0o644); err != nil {
			fmt.Println("makemacapp:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) < 5 {
		fmt.Println("usage: makemacapp <out.zip> <version> <icon.icns> <program>...")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3], os.Args[4:]); err != nil {
		fmt.Println("makemacapp:", err)
		os.Exit(1)
	}
}

func run(out, version, iconPath string, programPaths []string) error {
	icon, err := os.ReadFile(iconPath)
	if err != nil {
		return err
	}
	var programs [][]byte
	for _, path := range programPaths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		programs = append(programs, data)
	}
	program, err := macapp.Universal(programs...)
	if err != nil {
		return err
	}
	file, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := macapp.WriteZip(file, version, program, icon); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
