//go:build darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/macapp"
	"streaming-cdn-sync/internal/product"
	"streaming-cdn-sync/internal/update"
)

// The Mac: the app is FolderSync.app (from the disk image, or put in
// ~/Applications by the install command); it starts at sign-in from a
// LaunchAgent, which opens it in the background.

func agentLabel() string {
	if profile := app.Profile(); profile != "" {
		return "app.foldersync." + profile
	}
	return "app.foldersync"
}

func agentFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", agentLabel()+".plist")
}

// install makes the app start at sign-in. Opened from anywhere but an
// Applications folder (the Downloads folder, where macOS runs a downloaded
// app from a temporary copy), it first copies itself into ~/Applications
// and runs from there: it can update itself, and is found at sign-in.
func install(exe string) (string, error) {
	home, _ := os.UserHomeDir()
	if bundle := macapp.Bundle(exe); bundle != "" && home != "" && !macapp.Settled(bundle, home) {
		placed, err := macapp.Place(bundle, home)
		if err != nil {
			return "", err
		}
		reseal(macapp.Bundle(placed))
		exe = placed
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array><string>%s</string><string>--background</string></array>
	<key>RunAtLoad</key><true/>
	<key>AbandonProcessGroup</key><true/>
	<key>ProcessType</key><string>Interactive</string>
</dict>
</plist>
`, agentLabel(), xmlText(exe))
	path := agentFile()
	if current, err := os.ReadFile(path); err == nil && string(current) == plist {
		return exe, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return exe, os.WriteFile(path, []byte(plist), 0o644)
}

// The app updates as a whole (the signed FolderSync-mac.zip put in place of
// the app, macapp.Update): it keeps its signature, and with it what the
// person allowed it (the folders it may read). A program outside an app
// updates alone.
func updateManifest(exe string) string {
	if macapp.Bundle(exe) != "" {
		return macapp.ManifestName
	}
	return ""
}

func updateApply(exe string) func(exe, downloaded string) error {
	bundle := macapp.Bundle(exe)
	if bundle == "" {
		return nil
	}
	return func(_, downloaded string) error { return macapp.Update(bundle, downloaded) }
}

// afterUpdate tidies what the update left and, should the app's seal no
// longer hold (an older version updated by its program alone), seals it again.
func afterUpdate(exe string) {
	if bundle := macapp.Bundle(exe); bundle != "" {
		update.Tidy(exe)
		reseal(bundle)
	}
}

// reseal keeps an app's signature when it still holds (the app as signed,
// copied file by file), and signs the app ad hoc otherwise (an app built
// without a Developer ID, or changed since): macOS runs only sealed apps.
func reseal(bundle string) {
	if exec.Command("codesign", "--verify", "--strict", bundle).Run() == nil {
		return
	}
	_ = exec.Command("codesign", "--force", "--deep", "-s", "-", bundle).Run()
}

func startupInstalled() bool {
	_, err := os.Stat(agentFile())
	return err == nil
}

// uninstall removes the sign-in start and the app (FolderSync.app).
func uninstall(exe string) error {
	if err := os.Remove(agentFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// …/FolderSync.app/Contents/MacOS/FolderSync
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if strings.HasSuffix(bundle, ".app") && filepath.Base(bundle) == product.Name+".app" {
		return os.RemoveAll(bundle)
	}
	return nil
}

func xmlText(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

// appleScriptText quotes text for AppleScript.
func appleScriptText(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

func hasPicker() bool { return true }

func pickFolder(title string) (string, bool) {
	out, err := exec.Command("osascript", "-e", "activate", "-e",
		"POSIX path of (choose folder with prompt "+appleScriptText(title)+")").Output()
	path := strings.TrimRight(strings.TrimSpace(string(out)), "/")
	return path, err == nil && path != ""
}

func pickFiles(title, dir string) ([]string, bool) {
	script := []string{
		"activate",
		"set picked to choose file with prompt " + appleScriptText(title) + " default location (POSIX file " + appleScriptText(dir) + ") with multiple selections allowed",
		"set out to \"\"",
		"repeat with one in picked",
		"set out to out & POSIX path of one & linefeed",
		"end repeat",
		"return out",
	}
	var arguments []string
	for _, line := range script {
		arguments = append(arguments, "-e", line)
	}
	out, err := exec.Command("osascript", arguments...).Output()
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
	return exec.Command("open", target).Run()
}

// tell shows a message (a dialog; the terminal too when started from one).
func tell(message string) {
	fmt.Println(message)
	_ = exec.Command("osascript", "-e", "display dialog "+appleScriptText(message)+" with title "+appleScriptText(product.Name)+" buttons {\"OK\"} default button 1").Run()
}
