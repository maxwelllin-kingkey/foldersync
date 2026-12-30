//go:build windows

package win

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"streaming-cdn-sync/internal/lang"
	"streaming-cdn-sync/internal/update"
)

// The app installs itself, for the current user only (no administrator):
// the executable is copied to %LOCALAPPDATA%\Programs\<name>, starts with
// Windows, has a Start menu shortcut and an entry in Settings → Apps for
// removing it. Running a newer download installs it over the old one.

// Install describes the app being installed.
type Install struct {
	Name      string // the app's name: folder, registry keys, shortcut
	Publisher string
	Version   string
}

const (
	runKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\`
)

// Dir is where the app is installed.
func (in Install) Dir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", in.Name)
}

// Exe is the installed executable.
func (in Install) Exe() string { return filepath.Join(in.Dir(), in.Name+".exe") }

// Running: this process is the installed copy.
func (in Install) Running() bool {
	self, err := os.Executable()
	return err == nil && strings.EqualFold(filepath.Clean(self), filepath.Clean(in.Exe()))
}

func (in Install) shortcut() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`, in.Name+".lnk")
}

// Setup copies this executable into place (replacing an older one, which
// is asked to close first), registers it, and starts the installed copy.
//
// stopBackground ends the background program (it may run in another
// session, out of reach of AskToQuit) and waits for it.
func (in Install) Setup(stopBackground func()) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in.AskToQuit(10 * time.Second)
	if stopBackground != nil {
		stopBackground()
	}
	if err := os.MkdirAll(in.Dir(), 0o755); err != nil {
		return err
	}
	target := in.Exe()
	// A running executable cannot be overwritten, but it can be renamed aside.
	old, err := update.MoveAside(target)
	if err != nil {
		return lang.Error("replace_failed", target, err)
	}
	var copyErr error
	// A virus scanner may hold the folder's files for a moment.
	for attempt := 0; attempt < 10; attempt++ {
		if copyErr = copyExecutable(self, target); copyErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if copyErr != nil {
		if old != "" {
			_ = os.Rename(old, target)
		}
		return lang.Error("write_failed", target, copyErr)
	}
	if err := in.register(); err != nil {
		return err
	}
	_ = in.createShortcut()
	var startErr error
	for attempt := 0; attempt < 10; attempt++ {
		if startErr = exec.Command(target, "--started").Start(); startErr == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return lang.Error("installed_not_started", target, startErr)
}

func copyExecutable(from, to string) error {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(target, source); err != nil {
		target.Close()
		return err
	}
	return target.Close()
}

func (in Install) register() error {
	exe := in.Exe()
	run, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	_ = run.SetStringValue(in.Name, `"`+exe+`" --background`)
	run.Close()
	key, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey+in.Name, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	_ = key.SetStringValue("DisplayName", in.Name)
	_ = key.SetStringValue("DisplayVersion", in.Version)
	_ = key.SetStringValue("Publisher", in.Publisher)
	_ = key.SetStringValue("DisplayIcon", exe+",0")
	_ = key.SetStringValue("InstallLocation", in.Dir())
	_ = key.SetStringValue("UninstallString", `"`+exe+`" --uninstall`)
	_ = key.SetDWordValue("NoModify", 1)
	_ = key.SetDWordValue("NoRepair", 1)
	if info, err := os.Stat(exe); err == nil {
		_ = key.SetDWordValue("EstimatedSize", uint32(info.Size()/1024))
	}
	return nil
}

// Remove undoes Setup: closes the running copy, removes the registration
// and shortcut, and deletes the installed folder once this process exits.
// The user's synced folders are left as they are.
func (in Install) Remove() error {
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(in.Name)
		k.Close()
	}
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey+in.Name)
	_ = os.Remove(in.shortcut())
	if !in.Running() {
		return os.RemoveAll(in.Dir())
	}
	// A running program cannot delete its own file: a copy of it in the
	// temporary folder removes the installed folder once this one has ended
	// (as installers' uninstallers do), and Windows' temporary-file clean-up
	// takes the copy.
	self, err := os.Executable()
	if err != nil {
		return err
	}
	helper := filepath.Join(os.TempDir(), in.Name+"-remove.exe")
	if err := copyExecutable(self, helper); err != nil {
		return err
	}
	return exec.Command(helper, "--finish-remove", in.Dir(), "--after", fmt.Sprint(os.Getpid())).Start()
}

// FinishRemove deletes an installed folder (the copy Remove started does
// this): only the app's own folder under Programs, never anything else.
func (in Install) FinishRemove(dir string) error {
	dir = filepath.Clean(dir)
	if !strings.EqualFold(dir, filepath.Clean(in.Dir())) {
		return fmt.Errorf("not the installed folder: %s", dir)
	}
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = os.RemoveAll(dir); err == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return err
}

// ---- one running copy --------------------------------------------------------

var (
	procCreateMutex = kernel32.NewProc("CreateMutexW")
	procCreateEvent = kernel32.NewProc("CreateEventW")
	procOpenEvent   = kernel32.NewProc("OpenEventW")
	procSetEvent    = kernel32.NewProc("SetEvent")
)

// Instance holds the single-instance mutex while the app runs.
type Instance struct {
	mutex windows.Handle
	quit  windows.Handle
	show  windows.Handle
}

// ErrAlreadyRunning: another copy holds the instance.
var ErrAlreadyRunning = errors.New("already running")

// Claim makes this process the running copy, or reports that one is.
func (in Install) Claim() (*Instance, error) {
	name, _ := windows.UTF16PtrFromString(`Local\` + in.Name + "-Instance")
	handle, _, err := procCreateMutex.Call(0, 1, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		return nil, err
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(windows.Handle(handle))
		return nil, ErrAlreadyRunning
	}
	quitName, _ := windows.UTF16PtrFromString(`Local\` + in.Name + "-Quit")
	quit, _, _ := procCreateEvent.Call(0, 1, 0, uintptr(unsafe.Pointer(quitName)))
	showName, _ := windows.UTF16PtrFromString(`Local\` + in.Name + "-Show")
	show, _, _ := procCreateEvent.Call(0, 0, 0, uintptr(unsafe.Pointer(showName)))
	return &Instance{mutex: windows.Handle(handle), quit: windows.Handle(quit), show: windows.Handle(show)}, nil
}

// OnShowRequested calls fn each time another copy asks this one to show its window.
func (i *Instance) OnShowRequested(fn func()) {
	if i.show == 0 {
		return
	}
	go func() {
		for {
			if event, _ := windows.WaitForSingleObject(i.show, windows.INFINITE); event != windows.WAIT_OBJECT_0 {
				return
			}
			fn()
		}
	}()
}

// AskToShow asks the running copy to bring up its settings window.
func (in Install) AskToShow() bool {
	showName, _ := windows.UTF16PtrFromString(`Local\` + in.Name + "-Show")
	const eventModifyState = 0x0002
	event, _, _ := procOpenEvent.Call(eventModifyState, 0, uintptr(unsafe.Pointer(showName)))
	if event == 0 {
		return false
	}
	defer windows.CloseHandle(windows.Handle(event))
	result, _, _ := procSetEvent.Call(event)
	return result != 0
}

// QuitRequested returns a channel closed when another copy asks this one to close.
func (i *Instance) QuitRequested() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		windows.WaitForSingleObject(i.quit, windows.INFINITE)
		close(done)
	}()
	return done
}

// Release lets the next copy run.
func (i *Instance) Release() {
	windows.ReleaseMutex(i.mutex)
	windows.CloseHandle(i.mutex)
}

// AskToQuit asks a running copy to close and waits for it, up to wait.
func (in Install) AskToQuit(wait time.Duration) bool {
	quitName, _ := windows.UTF16PtrFromString(`Local\` + in.Name + "-Quit")
	const eventModifyState = 0x0002
	event, _, _ := procOpenEvent.Call(eventModifyState|windows.SYNCHRONIZE, 0, uintptr(unsafe.Pointer(quitName)))
	if event == 0 {
		return false // nothing running
	}
	procSetEvent.Call(event)
	windows.CloseHandle(windows.Handle(event))
	name, _ := windows.UTF16PtrFromString(`Local\` + in.Name + "-Instance")
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		handle, _, err := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(name)))
		if handle != 0 {
			windows.CloseHandle(windows.Handle(handle))
			if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
				return true
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// ---- Start menu shortcut (IShellLinkW through COM) ---------------------------

var (
	clsidShellLink = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type comVtable struct{ vtable *[32]uintptr }

func comCall(object *comVtable, slot int, args ...uintptr) error {
	all := append([]uintptr{uintptr(unsafe.Pointer(object))}, args...)
	result, _, _ := syscall.SyscallN(object.vtable[slot], all...)
	if int32(result) < 0 {
		return fmt.Errorf("com: 0x%08x", uint32(result))
	}
	return nil
}

func (in Install) createShortcut() error {
	procCoInitializeEx.Call(0, 0x2)
	defer procCoUninitialize.Call()
	var link *comVtable
	const clsctxInprocServer = 0x1
	result, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&link)))
	if int32(result) < 0 || link == nil {
		return fmt.Errorf("shortcut: 0x%08x", uint32(result))
	}
	defer comCall(link, 2)
	exe, _ := windows.UTF16PtrFromString(in.Exe())
	dir, _ := windows.UTF16PtrFromString(in.Dir())
	description, _ := windows.UTF16PtrFromString(in.Name)
	const setDescription, setWorkingDirectory, setIconLocation, setPath = 7, 9, 17, 20
	_ = comCall(link, setPath, uintptr(unsafe.Pointer(exe)))
	_ = comCall(link, setWorkingDirectory, uintptr(unsafe.Pointer(dir)))
	_ = comCall(link, setDescription, uintptr(unsafe.Pointer(description)))
	_ = comCall(link, setIconLocation, uintptr(unsafe.Pointer(exe)), 0)
	var file *comVtable
	if err := comCall(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		return err
	}
	defer comCall(file, 2)
	path, _ := windows.UTF16PtrFromString(in.shortcut())
	const save = 6
	return comCall(file, save, uintptr(unsafe.Pointer(path)), 1)
}
