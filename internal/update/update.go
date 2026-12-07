// Package update keeps the installed program current: it reads the
// version the website offers (downloads/foldersync-manifest.json), and when
// it is newer, downloads the program, checks its size and SHA-256 against
// the manifest, and puts it in place of the running one (renamed aside:
// Windows lets a running program be renamed, not overwritten). The caller
// then starts the new program and ends.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Manifest is what the website says about the current download.
type Manifest struct {
	Version string `json:"version"`
	File    string `json:"file"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

// Status is what the last check found.
type Status struct {
	Checked time.Time
	Latest  string
	// State: "current", "downloading", "ready", "failed".
	State string
	Error string
}

// Updater checks for and installs new versions of one program.
type Updater struct {
	// Origin is the website (the room's service, from the settings).
	Origin func() string
	// Exe is the installed program; Current its version.
	Exe     string
	Current string
	// Installed is called once a new version is in place: start it and end this one.
	Installed func(version string)
	Client    *http.Client
	// ManifestName is the version list for this platform (empty: ManifestFor this one).
	ManifestName string
	// Apply puts the checked download in place of the program (empty:
	// Replace; the Mac app downloads the whole app and puts that in place).
	Apply func(exe, downloaded string) error

	mu     sync.Mutex
	status Status
	busy   bool
}

// Newer: version a is later than b (major.minor.patch; anything after "-" is ignored).
func Newer(a, b string) bool {
	parse := func(v string) [3]int {
		var parts [3]int
		v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "-")
		for index, part := range strings.SplitN(v, ".", 3) {
			parts[index], _ = strconv.Atoi(part)
		}
		return parts
	}
	left, right := parse(a), parse(b)
	for index := range left {
		if left[index] != right[index] {
			return left[index] > right[index]
		}
	}
	return false
}

// Status is what the last check found.
func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

func (u *Updater) client() *http.Client {
	if u.Client != nil {
		return u.Client
	}
	return &http.Client{Timeout: 10 * time.Minute}
}

func (u *Updater) set(status Status) {
	u.mu.Lock()
	u.status = status
	u.mu.Unlock()
}

// Run checks a minute after start and then every few hours, until ctx ends.
func (u *Updater) Run(ctx context.Context, every time.Duration) {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		_, _ = u.Check(ctx)
		timer.Reset(every)
	}
}

// Check looks for a newer version now and installs it. It reports whether
// one was installed (Installed has then been called).
func (u *Updater) Check(ctx context.Context) (bool, error) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return false, errors.New("an update check is already running")
	}
	u.busy = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()
	origin := strings.TrimRight(u.Origin(), "/")
	manifest, err := u.fetch(ctx, origin)
	if err != nil {
		u.set(Status{Checked: time.Now(), State: "failed", Error: err.Error(), Latest: u.Status().Latest})
		return false, err
	}
	if !Newer(manifest.Version, u.Current) {
		u.set(Status{Checked: time.Now(), State: "current", Latest: manifest.Version})
		return false, nil
	}
	u.set(Status{Checked: time.Now(), State: "downloading", Latest: manifest.Version})
	downloaded := u.Exe + ".new"
	if err := u.download(ctx, origin, manifest, downloaded); err != nil {
		_ = os.Remove(downloaded)
		u.set(Status{Checked: time.Now(), State: "failed", Error: err.Error(), Latest: manifest.Version})
		return false, err
	}
	apply := u.Apply
	if apply == nil {
		apply = Replace
	}
	if err := apply(u.Exe, downloaded); err != nil {
		_ = os.Remove(downloaded)
		u.set(Status{Checked: time.Now(), State: "failed", Error: err.Error(), Latest: manifest.Version})
		return false, err
	}
	u.set(Status{Checked: time.Now(), State: "ready", Latest: manifest.Version})
	if u.Installed != nil {
		u.Installed(manifest.Version)
	}
	return true, nil
}

// Latest asks the website what its current download is, without fetching
// it (the phone app from the website shows a newer version to download).
func (u *Updater) Latest(ctx context.Context) (Manifest, error) {
	return u.fetch(ctx, strings.TrimRight(u.Origin(), "/"))
}

func (u *Updater) fetch(ctx context.Context, origin string) (Manifest, error) {
	name := u.ManifestName
	if name == "" {
		name = ManifestFor(runtime.GOOS, runtime.GOARCH)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/downloads/"+name, nil)
	if err != nil {
		return Manifest{}, err
	}
	request.Header.Set("Cache-Control", "no-cache")
	response, err := u.client().Do(request)
	if err != nil {
		return Manifest{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("the version list answered %d", response.StatusCode)
	}
	var manifest Manifest
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&manifest); err != nil {
		return Manifest{}, err
	}
	if manifest.Version == "" || manifest.Size <= 0 || len(manifest.SHA256) != 64 || manifest.File == "" || strings.ContainsAny(manifest.File, `/\`) {
		return Manifest{}, errors.New("the version list is incomplete")
	}
	return manifest, nil
}

// download fetches the program and checks it is exactly what the manifest says.
func (u *Updater) download(ctx context.Context, origin string, manifest Manifest, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/downloads/"+manifest.File, nil)
	if err != nil {
		return err
	}
	response, err := u.client().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the download answered %d", response.StatusCode)
	}
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, manifest.Size+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if written != manifest.Size {
		return fmt.Errorf("the download is %d bytes, not %d", written, manifest.Size)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, manifest.SHA256) {
		return errors.New("the download does not match its checksum")
	}
	return os.Chmod(target, 0o755) // Mac and Linux run only what may be run
}

// ManifestFor is the version list of a platform's download: Windows keeps
// the first one's name (older versions read it), the others name theirs.
func ManifestFor(goos, goarch string) string {
	if goos == "windows" {
		return "foldersync-manifest.json"
	}
	return "foldersync-manifest-" + goos + "-" + goarch + ".json"
}

// Replace puts downloaded in place of exe: the running program is renamed
// aside (exe + ".old", removed at the next start), the new one moved in.
func Replace(exe, downloaded string) error {
	old, err := MoveAside(exe)
	if err != nil {
		return err
	}
	if err := os.Rename(downloaded, exe); err != nil {
		if old != "" {
			_ = os.Rename(old, exe)
		}
		return err
	}
	return nil
}

// MoveAside renames a program (running or not: Windows lets a running
// program be renamed, not overwritten) to exe.old, so a new one can take its
// place. An exe.old still in use (an earlier version that has not ended yet)
// cannot be removed; this one then gets a name of its own (exe.old-<time>),
// which Tidy removes later. It returns where the program went ("" when there
// was none).
func MoveAside(exe string) (string, error) {
	if _, err := os.Stat(exe); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	old := exe + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		old = fmt.Sprintf("%s.old-%d", exe, time.Now().UnixNano())
	}
	var err error
	// A virus scanner may hold a just-written program for a moment.
	for attempt := 0; attempt < 20; attempt++ {
		if err = os.Rename(exe, old); err == nil {
			return old, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return "", err
}

// Tidy removes what earlier updates left (old programs, a partial download).
func Tidy(exe string) {
	_ = os.Remove(exe + ".old")
	_ = os.Remove(exe + ".new")
	if aside, _ := filepath.Glob(exe + ".old-*"); len(aside) > 0 {
		for _, file := range aside {
			_ = os.Remove(file)
		}
	}
}
