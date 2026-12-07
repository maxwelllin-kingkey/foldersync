package macapp

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"streaming-cdn-sync/internal/update"
)

// program is the smallest Mac program file for a processor (a header, no commands).
func program(cpu macho.Cpu, sub uint32, filler byte) []byte {
	data := make([]byte, 32+64)
	binary.LittleEndian.PutUint32(data[0:], macho.Magic64)
	binary.LittleEndian.PutUint32(data[4:], uint32(cpu))
	binary.LittleEndian.PutUint32(data[8:], sub)
	binary.LittleEndian.PutUint32(data[12:], uint32(macho.TypeExec))
	for index := 32; index < len(data); index++ {
		data[index] = filler
	}
	return data
}

func TestUniversalHoldsEachProgram(t *testing.T) {
	arm, intel := program(macho.CpuArm64, 0, 0xaa), program(macho.CpuAmd64, 0x80000003, 0xbb)
	fat, err := Universal(arm, intel)
	if err != nil {
		t.Fatal(err)
	}
	file, err := macho.NewFatFile(bytes.NewReader(fat))
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Arches) != 2 {
		t.Fatalf("%d parts", len(file.Arches))
	}
	for index, want := range [][]byte{arm, intel} {
		arch := file.Arches[index]
		if arch.Offset%(1<<14) != 0 || arch.Align != 14 {
			t.Fatalf("part %d at %d, align %d", index, arch.Offset, arch.Align)
		}
		if got := fat[arch.Offset : arch.Offset+arch.Size]; !bytes.Equal(got, want) {
			t.Fatalf("part %d differs", index)
		}
	}
	if file.Arches[0].Cpu != macho.CpuArm64 || file.Arches[1].Cpu != macho.CpuAmd64 || file.Arches[1].SubCpu != 3 {
		t.Fatalf("parts %+v %+v", file.Arches[0].FatArchHeader, file.Arches[1].FatArchHeader)
	}
	if _, err := Universal(arm, program(macho.CpuArm64, 0, 1)); err == nil {
		t.Fatal("two programs for one processor were joined")
	}
	if _, err := Universal([]byte("not a program")); err == nil {
		t.Fatal("a file that is no Mac program was joined")
	}
}

func TestZipHoldsTheApp(t *testing.T) {
	var buffer bytes.Buffer
	if err := WriteZip(&buffer, "1.2.3", []byte("program"), []byte("icon")); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*zip.File{}
	for _, file := range archive.File {
		files[file.Name] = file
	}
	read := func(name string) string {
		t.Helper()
		file := files[name]
		if file == nil {
			t.Fatalf("%s is missing", name)
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		data, _ := io.ReadAll(reader)
		return string(data)
	}
	if got := read("FolderSync.app/Contents/MacOS/FolderSync"); got != "program" {
		t.Fatalf("program %q", got)
	}
	if mode := files["FolderSync.app/Contents/MacOS/FolderSync"].Mode(); mode.Perm() != 0o755 {
		t.Fatalf("the program is not executable: %v", mode)
	}
	if got := read("FolderSync.app/Contents/Resources/FolderSync.icns"); got != "icon" {
		t.Fatalf("icon %q", got)
	}
	plist := read("FolderSync.app/Contents/Info.plist")
	for _, want := range []string{"<string>1.2.3</string>", "<key>LSUIElement</key><true/>", "<string>12.0</string>", "<string>app.foldersync</string>"} {
		if !strings.Contains(plist, want) {
			t.Fatalf("Info.plist lacks %s", want)
		}
	}
	if !files["FolderSync.app/Contents/MacOS/"].Mode().IsDir() {
		t.Fatal("folders are not folders")
	}
}

func TestOpenedFromDownloadsTheAppMovesToApplications(t *testing.T) {
	home := t.TempDir()
	downloaded := filepath.Join(home, "Downloads", "FolderSync.app")
	exe := filepath.Join(downloaded, "Contents", "MacOS", "FolderSync")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(downloaded, "Contents", "Info.plist"), []byte("plist"), 0o644); err != nil {
		t.Fatal(err)
	}
	if Bundle(exe) != downloaded {
		t.Fatalf("bundle %q", Bundle(exe))
	}
	if Bundle(filepath.Join(home, "foldersync")) != "" {
		t.Fatal("a program outside an app has a bundle")
	}
	if Settled(downloaded, home) {
		t.Fatal("the Downloads folder counts as Applications")
	}
	// An older copy is replaced.
	old := filepath.Join(home, "Applications", "FolderSync.app", "Contents", "MacOS", "FolderSync")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	placed, err := Place(downloaded, home)
	if err != nil {
		t.Fatal(err)
	}
	if placed != old {
		t.Fatalf("placed at %s", placed)
	}
	if data, _ := os.ReadFile(placed); string(data) != "new" {
		t.Fatalf("the copy holds %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(home, "Applications", "FolderSync.app", "Contents", "Info.plist")); string(data) != "plist" {
		t.Fatal("the app's other files were not copied")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(placed); info.Mode().Perm()&0o111 == 0 {
			t.Fatal("the copied program is not executable")
		}
	}
	if !Settled(Bundle(placed), home) {
		t.Fatal("the placed app is not settled")
	}
	entries, _ := os.ReadDir(filepath.Join(home, "Applications"))
	if len(entries) != 1 {
		t.Fatalf("left behind in Applications: %v", entries)
	}
}

func TestBackgroundFitsTheWindow(t *testing.T) {
	picture, err := png.Decode(bytes.NewReader(Background()))
	if err != nil {
		t.Fatal(err)
	}
	if bounds := picture.Bounds(); bounds.Dx() != WindowWidth || bounds.Dy() != WindowHeight {
		t.Fatalf("size %v", bounds)
	}
	ink := func(x, y int) bool { r, _, _, _ := picture.At(x, y).RGBA(); return r>>8 < 0x80 }
	if !ink((AppX+ApplicationsX)/2, IconY) || ink(AppX, IconY) || ink(ApplicationsX, IconY) || ink(10, 10) {
		t.Fatal("the arrow is not between the two icons")
	}
}

// The app updates as a whole: the website's FolderSync-mac.zip, checked
// against its version list, takes the installed app's place.
func TestTheAppUpdatesAsAWhole(t *testing.T) {
	var download bytes.Buffer
	if err := WriteZip(&download, "0.9.0", []byte("new program"), []byte("new icon")); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(download.Bytes())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/downloads/" + ManifestName:
			_ = json.NewEncoder(w).Encode(update.Manifest{Version: "0.9.0", File: "FolderSync-mac.zip", Size: int64(download.Len()), SHA256: hex.EncodeToString(sum[:])})
		case "/downloads/FolderSync-mac.zip":
			_, _ = w.Write(download.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	applications := t.TempDir()
	bundle := filepath.Join(applications, "FolderSync.app")
	exe := filepath.Join(bundle, "Contents", "MacOS", "FolderSync")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old program"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A file only the old app has is gone after the update.
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "stale"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	installed := ""
	updater := &update.Updater{
		Origin: func() string { return server.URL }, Exe: exe, Current: "0.8.0", ManifestName: ManifestName,
		Apply:     func(_, downloaded string) error { return Update(bundle, downloaded) },
		Installed: func(version string) { installed = version },
	}
	if done, err := updater.Check(context.Background()); err != nil || !done || installed != "0.9.0" {
		t.Fatalf("update: %v %v %q", done, err, installed)
	}
	if data, _ := os.ReadFile(exe); string(data) != "new program" {
		t.Fatalf("the program is %q", data)
	}
	if plist, _ := os.ReadFile(filepath.Join(bundle, "Contents", "Info.plist")); !strings.Contains(string(plist), "<string>0.9.0</string>") {
		t.Fatal("the app's description is not the new one")
	}
	if _, err := os.Stat(filepath.Join(bundle, "Contents", "stale")); err == nil {
		t.Fatal("the old app's files are left")
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(exe); info.Mode().Perm()&0o111 == 0 {
			t.Fatal("the new program is not executable")
		}
	}
	if entries, _ := os.ReadDir(applications); len(entries) != 1 {
		t.Fatalf("left beside the app: %v", entries)
	}
}

// A zip with anything but the app in it (a path out of the app, a link) is
// refused, and the installed app stays as it was.
func TestAnUpdateOutsideTheAppIsRefused(t *testing.T) {
	for name, entry := range map[string]*zip.FileHeader{
		"leaving":  {Name: "FolderSync.app/../evil"},
		"absolute": {Name: "/FolderSync.app/x"},
		"other":    {Name: "Other.app/Contents/MacOS/FolderSync"},
		"link": func() *zip.FileHeader {
			h := &zip.FileHeader{Name: "FolderSync.app/Contents/link"}
			h.SetMode(os.ModeSymlink | 0o777)
			return h
		}(),
	} {
		dir := t.TempDir()
		var buffer bytes.Buffer
		if err := WriteZip(&buffer, "1.0.0", []byte("program"), nil); err != nil {
			t.Fatal(err)
		}
		// The app, then the extra entry.
		source, _ := zip.NewReader(bytes.NewReader(buffer.Bytes()), int64(buffer.Len()))
		file, _ := os.Create(filepath.Join(dir, "update.zip"))
		writer := zip.NewWriter(file)
		for _, existing := range source.File {
			_ = writer.Copy(existing)
		}
		part, _ := writer.CreateHeader(entry)
		_, _ = part.Write([]byte("x"))
		_ = writer.Close()
		_ = file.Close()

		bundle := filepath.Join(dir, "FolderSync.app")
		exe := filepath.Join(bundle, "Contents", "MacOS", "FolderSync")
		_ = os.MkdirAll(filepath.Dir(exe), 0o755)
		_ = os.WriteFile(exe, []byte("old"), 0o755)
		if err := Update(bundle, filepath.Join(dir, "update.zip")); err == nil {
			t.Fatalf("%s: the zip was taken", name)
		}
		if data, _ := os.ReadFile(exe); string(data) != "old" {
			t.Fatalf("%s: the app changed", name)
		}
		if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
			t.Fatalf("%s: a file was written outside the app", name)
		}
	}
}

// On a Mac with the signed download (MAC_SIGNED_ZIP, CI after signing): the
// app the updater puts in place is still signed with the Developer ID, the
// signature holds, and macOS accepts it as notarized.
func TestTheSignedAppStaysSigned(t *testing.T) {
	signed := os.Getenv("MAC_SIGNED_ZIP")
	if runtime.GOOS != "darwin" || signed == "" {
		t.Skip("needs a Mac and the signed FolderSync-mac.zip (MAC_SIGNED_ZIP)")
	}
	bundle := filepath.Join(t.TempDir(), "FolderSync.app")
	exe := filepath.Join(bundle, "Contents", "MacOS", "FolderSync")
	_ = os.MkdirAll(filepath.Dir(exe), 0o755)
	_ = os.WriteFile(exe, []byte("old"), 0o755)
	if err := Update(bundle, signed); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("codesign", "--verify", "--strict", "--verbose=2", bundle).CombinedOutput(); err != nil {
		t.Fatalf("the signature does not hold: %v\n%s", err, out)
	}
	out, _ := exec.Command("codesign", "-dv", "--verbose=2", bundle).CombinedOutput()
	if !strings.Contains(string(out), "Authority=Developer ID Application") || !strings.Contains(string(out), "runtime") {
		t.Fatalf("not signed with a Developer ID and the hardened runtime:\n%s", out)
	}
	if out, err := exec.Command("spctl", "--assess", "--type", "execute", "--verbose=2", bundle).CombinedOutput(); err != nil || !strings.Contains(string(out), "Notarized Developer ID") {
		t.Fatalf("macOS does not accept it: %v\n%s", err, out)
	}
}
