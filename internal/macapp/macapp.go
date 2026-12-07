// Package macapp makes and places the Mac app, FolderSync.app: the
// download (a zip of the app, with one program for Apple silicon and Intel
// Macs) is built here on any system, and the app moves itself into the
// user's Applications folder when it is first opened from somewhere else.
package macapp

import (
	"archive/zip"
	"bytes"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Name is the app's name (FolderSync.app, its program Contents/MacOS/FolderSync).
const Name = "FolderSync"

// MinimumSystem is the oldest macOS the program runs on (what Go needs).
const MinimumSystem = "12.0"

// Universal joins Mac programs for different processors into one (a "fat"
// file, as lipo makes): each macOS picks the part for its processor.
func Universal(programs ...[]byte) ([]byte, error) {
	if len(programs) == 0 {
		return nil, errors.New("no programs")
	}
	const align = 14 // parts start on 16 KiB boundaries (2^14)
	type part struct {
		cpu, sub uint32
		data     []byte
		offset   uint32
	}
	parts := make([]part, 0, len(programs))
	offset := uint32(8 + 20*len(programs))
	seen := map[uint32]bool{}
	for _, program := range programs {
		file, err := macho.NewFile(bytes.NewReader(program))
		if err != nil {
			return nil, fmt.Errorf("not a Mac program: %w", err)
		}
		cpu := uint32(file.Cpu)
		if seen[cpu] {
			return nil, fmt.Errorf("two programs for %v", file.Cpu)
		}
		seen[cpu] = true
		offset = (offset + 1<<align - 1) &^ (1<<align - 1)
		// The capability bits (the top byte) stay out of the fat header.
		parts = append(parts, part{cpu: cpu, sub: file.SubCpu &^ 0xff000000, data: program, offset: offset})
		offset += uint32(len(program))
	}
	out := make([]byte, offset)
	binary.BigEndian.PutUint32(out[0:], macho.MagicFat)
	binary.BigEndian.PutUint32(out[4:], uint32(len(parts)))
	for index, p := range parts {
		header := out[8+20*index:]
		binary.BigEndian.PutUint32(header[0:], p.cpu)
		binary.BigEndian.PutUint32(header[4:], p.sub)
		binary.BigEndian.PutUint32(header[8:], p.offset)
		binary.BigEndian.PutUint32(header[12:], uint32(len(p.data)))
		binary.BigEndian.PutUint32(header[16:], align)
		copy(out[p.offset:], p.data)
	}
	return out, nil
}

// InfoPlist describes the app to macOS: no Dock icon (it lives in the
// menu bar and the browser), the version, the oldest macOS it runs on.
func InfoPlist(version string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>` + Name + `</string>
  <key>CFBundleDisplayName</key><string>` + Name + `</string>
  <key>CFBundleIdentifier</key><string>app.foldersync</string>
  <key>CFBundleExecutable</key><string>` + Name + `</string>
  <key>CFBundleIconFile</key><string>` + Name + `</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>` + version + `</string>
  <key>CFBundleVersion</key><string>` + version + `</string>
  <key>LSMinimumSystemVersion</key><string>` + MinimumSystem + `</string>
  <key>LSUIElement</key><true/>
</dict>
</plist>
`
}

// WriteZip writes the download: FolderSync.app with its program (from
// Universal), icon and description, the program marked executable.
func WriteZip(w io.Writer, version string, program, icon []byte) error {
	archive := zip.NewWriter(w)
	// A fixed time: the same build gives the same file.
	when := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(name string, mode fs.FileMode, data []byte) error {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: when}
		if mode.IsDir() {
			header.Method = zip.Store
		}
		header.SetMode(mode)
		file, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = file.Write(data)
		return err
	}
	app := Name + ".app/"
	for _, entry := range []struct {
		name string
		mode fs.FileMode
		data []byte
	}{
		{app, fs.ModeDir | 0o755, nil},
		{app + "Contents/", fs.ModeDir | 0o755, nil},
		{app + "Contents/Info.plist", 0o644, []byte(InfoPlist(version))},
		{app + "Contents/MacOS/", fs.ModeDir | 0o755, nil},
		{app + "Contents/MacOS/" + Name, 0o755, program},
		{app + "Contents/Resources/", fs.ModeDir | 0o755, nil},
		{app + "Contents/Resources/" + Name + ".icns", 0o644, icon},
	} {
		if err := add(entry.name, entry.mode, entry.data); err != nil {
			return err
		}
	}
	return archive.Close()
}

// Bundle is the app a program runs in (…/FolderSync.app/Contents/MacOS/x),
// or "" when it runs outside one.
func Bundle(exe string) string {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if filepath.Base(filepath.Dir(exe)) != "MacOS" || filepath.Base(filepath.Dir(filepath.Dir(exe))) != "Contents" ||
		!strings.HasSuffix(bundle, ".app") {
		return ""
	}
	return bundle
}

// Settled: the app is in an Applications folder (the Mac's or the user's).
// Opened anywhere else (the Downloads folder, where macOS runs a downloaded
// app from a temporary read-only copy, or a disk image) it would be gone or
// unwritable later: no updates, and no start at sign-in.
func Settled(bundle, home string) bool {
	parent := filepath.Dir(bundle)
	return parent == "/Applications" || parent == filepath.Join(home, "Applications")
}

// Place copies the app into the user's Applications folder (replacing an
// older copy there) and returns the program's path in the copy. The copy
// is made file by file, so it carries no download mark: macOS opens it
// without asking again.
func Place(bundle, home string) (string, error) {
	applications := filepath.Join(home, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(applications, Name+".app")
	if err := swap(target, func(copied string) error { return copyTree(bundle, copied) }); err != nil {
		return "", err
	}
	return filepath.Join(target, "Contents", "MacOS", Name), nil
}

// ManifestName is the version list of the Mac app's updates: the whole app
// (FolderSync-mac.zip, signed), so an updated app keeps its signature.
const ManifestName = "foldersync-manifest-mac.json"

// Update puts the app in a downloaded zip (FolderSync-mac.zip, checked
// against its version list) in place of the app bundle: file by file, as
// signed, so the app's signature and its permissions carry over.
func Update(bundle, zipFile string) error {
	return swap(bundle, func(copied string) error { return unzip(zipFile, filepath.Dir(copied)) })
}

// swap makes a new copy of an app beside target (in a hidden folder, put
// there by fill) and puts it in target's place. The old copy is set aside
// first (a running program's file may be replaced on the Mac: it keeps
// running from the file it opened) and then removed.
func swap(target string, fill func(copied string) error) error {
	staging, err := os.MkdirTemp(filepath.Dir(target), ".FolderSync-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	copied := filepath.Join(staging, Name+".app")
	if err := fill(copied); err != nil {
		return err
	}
	if info, err := os.Stat(filepath.Join(copied, "Contents", "MacOS", Name)); err != nil || !info.Mode().IsRegular() {
		return errors.New("the new app has no program")
	}
	old := filepath.Join(staging, "old.app")
	if err := os.Rename(target, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(copied, target); err != nil {
		_ = os.Rename(old, target)
		return err
	}
	return nil
}

// unzip unpacks the app (FolderSync.app/…) from a zip into dir. Anything
// else in the zip (what a Mac adds, __MACOSX/) is skipped; links and paths
// leaving the app are refused.
func unzip(zipFile, dir string) error {
	archive, err := zip.OpenReader(zipFile)
	if err != nil {
		return err
	}
	defer archive.Close()
	prefix := Name + ".app/"
	for _, file := range archive.File {
		name := file.Name
		if strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		if !strings.HasPrefix(name, prefix) || strings.Contains(name, `\`) || !fs.ValidPath(strings.TrimSuffix(name, "/")) {
			return fmt.Errorf("the zip holds %q", name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		mode := file.Mode()
		switch {
		case mode.IsDir():
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case mode.IsRegular():
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := unzipFile(file, target, mode.Perm()|0o600); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the zip holds %q, not a file", name)
		}
	}
	return nil
}

func unzipFile(file *zip.File, target string, mode fs.FileMode) error {
	in, err := file.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, 1<<30)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func copyTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			return os.MkdirAll(destination, 0o755)
		case entry.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, destination)
		case entry.Type().IsRegular():
			return copyFile(path, destination, info.Mode().Perm())
		}
		return nil
	})
}

func copyFile(source, target string, mode fs.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// The disk image's window (FolderSync.dmg, installer/make-dmg.sh): the app
// on the left, Applications on the right, an arrow from one to the other.
const (
	WindowWidth, WindowHeight  = 640, 400
	AppX, ApplicationsX, IconY = 170, 470, 190
)

// Background is the disk image window's picture (PNG): a pale ground and
// an arrow from where the app sits to the Applications folder.
func Background() []byte {
	const sub = 4 // samples per pixel side, for smooth edges
	ground := color.RGBA{0xf4, 0xf7, 0xf7, 0xff}
	ink := color.RGBA{0x16, 0x7e, 0x72, 0xff}
	left, right := float64(AppX+90), float64(ApplicationsX-90)
	head := 34.0
	inArrow := func(x, y float64) bool {
		dy := y - IconY
		if x >= left && x <= right-head && dy >= -5 && dy <= 5 {
			return true
		}
		// The head: a triangle from (right-head, ±22) to (right, 0).
		if x >= right-head && x <= right {
			half := 22 * (right - x) / head
			return dy >= -half && dy <= half
		}
		return false
	}
	picture := image.NewRGBA(image.Rect(0, 0, WindowWidth, WindowHeight))
	for py := 0; py < WindowHeight; py++ {
		for px := 0; px < WindowWidth; px++ {
			covered := 0
			for sy := 0; sy < sub; sy++ {
				for sx := 0; sx < sub; sx++ {
					if inArrow(float64(px)+(float64(sx)+0.5)/sub, float64(py)+(float64(sy)+0.5)/sub) {
						covered++
					}
				}
			}
			share := float64(covered) / (sub * sub)
			mix := func(a, b uint8) uint8 { return uint8(float64(a)*(1-share) + float64(b)*share + 0.5) }
			picture.SetRGBA(px, py, color.RGBA{mix(ground.R, ink.R), mix(ground.G, ink.G), mix(ground.B, ink.B), 0xff})
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, picture)
	return out.Bytes()
}
