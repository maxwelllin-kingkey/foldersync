//go:build windows

// cfdemo makes a sync root with a synced file, a file to come and an edited
// file, to look at in File Explorer; -remove undoes it.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/registry"

	"streaming-cdn-sync/internal/cloud"
)

func main() {
	root := flag.String("root", "", "folder to use as the demo sync root")
	remove := flag.Bool("remove", false, "unregister the demo sync root")
	unregisterID := flag.String("unregister-id", "", "unregister a sync root by its id (cleanup after tests)")
	list := flag.Bool("list", false, "list this user's sync roots in the registry")
	flag.Parse()
	if *unregisterID != "" {
		fmt.Println("unregister:", cloud.UnregisterShell(*unregisterID))
		return
	}
	if *list {
		listRoots()
		return
	}
	if *root == "" {
		fmt.Println("usage: cfdemo -root <folder> [-remove]")
		os.Exit(2)
	}
	id, err := cloud.SyncRootID("FolderSync", "demo")
	if err != nil {
		fmt.Println("id:", err)
		os.Exit(1)
	}
	if *remove {
		fmt.Println("unregister:", cloud.UnregisterShell(id))
		return
	}
	_ = os.MkdirAll(*root, 0o755)
	if err := cloud.RegisterShell(cloud.RootInfo{ID: id, Path: *root, DisplayName: "FolderSync Demo", Icon: `%SystemRoot%\system32\imageres.dll,-1043`, Version: "0.1"}); err != nil {
		fmt.Println("register:", err)
		os.Exit(1)
	}
	fmt.Println("registered", id)
	synced := filepath.Join(*root, "synced.txt")
	_ = os.WriteFile(synced, []byte("this one is synced"), 0o644)
	fmt.Println("synced:", cloud.Convert(synced, true))
	edited := filepath.Join(*root, "edited-here.txt")
	_ = os.WriteFile(edited, []byte("edited, not synced yet"), 0o644)
	fmt.Println("edited:", cloud.Convert(edited, false))
	fmt.Println("coming:", cloud.CreatePlaceholder(*root, "coming-from-laptop.mp4", 250<<20, time.Now().Add(-time.Hour), []byte("coming")))
	for _, name := range []string{"synced.txt", "edited-here.txt", "coming-from-laptop.mp4"} {
		state, err := cloud.StateOf(filepath.Join(*root, name))
		fmt.Printf("%-26s %+v %v\n", name, state, err)
	}
}

func listRoots() {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\SyncRootManager`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		fmt.Println("list:", err)
		return
	}
	defer key.Close()
	names, _ := key.ReadSubKeyNames(-1)
	for _, name := range names {
		fmt.Println(name)
	}
}
