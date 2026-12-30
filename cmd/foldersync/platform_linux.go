//go:build linux

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/product"
	"streaming-cdn-sync/internal/win"
)

// Linux: the program is copied to ~/.local/share/FolderSync (the command
// `foldersync` in ~/.local/bin points at it), gets a launcher entry with
// its icon, and starts at sign-in from an autostart entry.

func home() string {
	dir, _ := os.UserHomeDir()
	return dir
}

func dataHome() string {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(home(), ".local", "share")
}

func configHome() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(home(), ".config")
}

func entryName() string {
	if profile := app.Profile(); profile != "" {
		return "foldersync-" + profile + ".desktop"
	}
	return "foldersync.desktop"
}

func installedExe() string { return filepath.Join(dataHome(), product.Name, "foldersync") }
func commandLink() string  { return filepath.Join(home(), ".local", "bin", "foldersync") }
func launcherFile() string { return filepath.Join(dataHome(), "applications", entryName()) }
func autostartFile() string {
	return filepath.Join(configHome(), "autostart", entryName())
}
func iconFile() string {
	return filepath.Join(dataHome(), "icons", "hicolor", "256x256", "apps", "foldersync.png")
}

// install copies the program into place (unless it runs from there),
// and writes the command, the launcher entry, its icon and the autostart entry.
func install(exe string) (string, error) {
	target := installedExe()
	if exe != target {
		if err := copyProgram(exe, target); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(filepath.Dir(commandLink()), 0o755); err == nil {
		if current, err := os.Readlink(commandLink()); err != nil || current != target {
			_ = os.Remove(commandLink())
			_ = os.Symlink(target, commandLink())
		}
	}
	if err := os.MkdirAll(filepath.Dir(iconFile()), 0o755); err == nil {
		_ = os.WriteFile(iconFile(), win.AppIconPNG(256), 0o644)
	}
	entry := func(arguments, comment string, extra string) string {
		return fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nComment=%s\nExec=\"%s\"%s\nIcon=foldersync\nTerminal=false\nCategories=Network;FileTransfer;\n%s",
			product.Name, comment, target, arguments, extra)
	}
	if err := writeFile(launcherFile(), entry("", lang.T("launcher_comment"), "")); err != nil {
		return "", err
	}
	if err := writeFile(autostartFile(), entry(" --background", lang.T("autostart_comment"), "X-GNOME-Autostart-enabled=true\nNoDisplay=true\n")); err != nil {
		return "", err
	}
	return target, nil
}

func afterUpdate(string) {}

// Linux updates the program alone (update.Replace).
func updateManifest(string) string                          { return "" }
func updateApply(string) func(exe, downloaded string) error { return nil }

func startupInstalled() bool {
	_, err := os.Stat(autostartFile())
	return err == nil
}

// copyProgram puts the program at target: written beside it, then renamed
// over it (a running copy keeps its old file until it ends).
func copyProgram(from, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	temporary := target + ".new"
	out, err := os.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, source); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(temporary, target)
}

func writeFile(path, text string) error {
	if current, err := os.ReadFile(path); err == nil && string(current) == text {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// uninstall removes what install wrote.
func uninstall(string) error {
	for _, path := range []string{autostartFile(), launcherFile(), iconFile(), installedExe()} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if current, err := os.Readlink(commandLink()); err == nil && current == installedExe() {
		_ = os.Remove(commandLink())
	}
	_ = os.Remove(filepath.Dir(installedExe()))
	return nil
}

// pickFolder and pickFiles use the desktop's own dialog (zenity on GNOME
// and most others, kdialog on KDE); without either the settings page asks
// for the path instead.
func hasPicker() bool {
	for _, name := range []string{"zenity", "kdialog"} {
		if _, err := exec.LookPath(name); err == nil {
			return true
		}
	}
	return false
}

func pickFolder(title string) (string, bool) {
	if path, err := exec.LookPath("zenity"); err == nil {
		out, err := exec.Command(path, "--file-selection", "--directory", "--title="+title).Output()
		picked := strings.TrimSpace(string(out))
		return picked, err == nil && picked != ""
	}
	if path, err := exec.LookPath("kdialog"); err == nil {
		out, err := exec.Command(path, "--title", title, "--getexistingdirectory", home()).Output()
		picked := strings.TrimSpace(string(out))
		return picked, err == nil && picked != ""
	}
	return "", false
}

func pickFiles(title, dir string) ([]string, bool) {
	var out []byte
	var err error
	if path, lookErr := exec.LookPath("zenity"); lookErr == nil {
		out, err = exec.Command(path, "--file-selection", "--multiple", "--separator=\n", "--title="+title, "--filename="+dir+"/").Output()
	} else if path, lookErr := exec.LookPath("kdialog"); lookErr == nil {
		out, err = exec.Command(path, "--title", title, "--getopenfilename", dir, "--multiple", "--separate-output").Output()
	} else {
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paths = append(paths, line)
		}
	}
	return paths, len(paths) > 0
}

func openPath(target string) error {
	return exec.Command("xdg-open", target).Start()
}

// tell shows a message: in the terminal, and as a dialog when the desktop has one.
func tell(message string) {
	fmt.Println(message)
	if path, err := exec.LookPath("zenity"); err == nil {
		_ = exec.Command(path, "--info", "--title="+product.Name, "--text="+message).Run()
	} else if path, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command(path, product.Name, message).Run()
	}
}
