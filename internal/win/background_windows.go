//go:build windows

package win

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The background program starts with the computer through a startup task
// (Task Scheduler): at boot, as the user who installed it, without their
// password ("S4U": the task reaches local files and the internet, which is
// all it needs), before anyone signs in; restarted when it fails, and
// checked every five minutes (a second copy ends at once). Making the task
// needs an administrator's approval once (UAC); without it the app still
// works, from sign-in on.

var procShellExecuteEx = shell32.NewProc("ShellExecuteExW")

type shellExecuteInfo struct {
	CbSize       uint32
	FMask        uint32
	Hwnd         uintptr
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     uintptr
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    uintptr
	DwHotKey     uint32
	HIcon        uintptr
	HProcess     windows.Handle
}

// ErrDeclined: the administrator approval was refused.
var ErrDeclined = errors.New("the administrator approval was declined")

// RunElevated runs exe with arguments as administrator (the UAC prompt)
// and waits for it; the error carries its exit code.
func RunElevated(exe string, arguments []string) error {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	quoted := make([]string, len(arguments))
	for index, argument := range arguments {
		quoted[index] = syscall.EscapeArg(argument)
	}
	parameters, _ := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	info := shellExecuteInfo{FMask: 0x40 | 0x100 /* NOCLOSEPROCESS, NOASYNC */, LpVerb: verb, LpFile: file, LpParameters: parameters, Hwnd: dialogOwner.Load()}
	info.CbSize = uint32(unsafe.Sizeof(info))
	if ok, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return ErrDeclined
		}
		return err
	}
	if info.HProcess == 0 {
		return errors.New("the elevated program did not start")
	}
	defer windows.CloseHandle(info.HProcess)
	_, _ = windows.WaitForSingleObject(info.HProcess, windows.INFINITE)
	var code uint32
	_ = windows.GetExitCodeProcess(info.HProcess, &code)
	if code != 0 {
		return fmt.Errorf("the elevated program ended with %d", code)
	}
	return nil
}

func xmlEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(value)
}

// taskXML is the startup task for exe, as user (a SID).
func taskXML(description, user, exe string) string {
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>` + xmlEscape(description) + `</Description></RegistrationInfo>
  <Triggers>
    <BootTrigger><Enabled>true</Enabled></BootTrigger>
    <TimeTrigger>
      <Repetition><Interval>PT5M</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition>
      <StartBoundary>2026-01-01T00:00:00</StartBoundary>
      <Enabled>true</Enabled>
    </TimeTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author"><UserId>` + xmlEscape(user) + `</UserId><LogonType>S4U</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>5</Priority>
    <RestartOnFailure><Interval>PT1M</Interval><Count>999</Count></RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec><Command>` + xmlEscape(exe) + `</Command><Arguments>--service</Arguments><WorkingDirectory>` + xmlEscape(filepath.Dir(exe)) + `</WorkingDirectory></Exec>
  </Actions>
</Task>
`
}

// CreateStartupTask makes (or replaces) the task; it must run as administrator.
func CreateStartupTask(name, description, user, exe string) error {
	encoded := utf16.Encode([]rune(taskXML(description, user, exe)))
	data := make([]byte, 2+len(encoded)*2)
	data[0], data[1] = 0xFF, 0xFE // UTF-16LE byte order mark
	for index, unit := range encoded {
		binary.LittleEndian.PutUint16(data[2+index*2:], unit)
	}
	file := filepath.Join(os.TempDir(), name+"-task.xml")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return err
	}
	defer os.Remove(file)
	return schtasks("/Create", "/TN", name, "/XML", file, "/F")
}

// DeleteStartupTask removes the task; it must run as administrator.
func DeleteStartupTask(name string) error {
	return schtasks("/Delete", "/TN", name, "/F")
}

func schtasks(arguments ...string) error {
	command := exec.Command("schtasks.exe", arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// CurrentUserSID is the signed-in user's SID (for the task's principal).
func CurrentUserSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// The app's own registry key (HKCU\Software\<name>) notes that the startup
// task exists, and that the user was asked about it. Earlier versions kept
// the first under the app's uninstall entry, still read.
const (
	backgroundValue = "BackgroundTask"
	askedValue      = "BackgroundAsked"
)

func (in Install) appKey() string { return `Software\` + in.Name }

func (in Install) setFlag(name string, on bool) {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, in.appKey(), registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	if on {
		_ = key.SetDWordValue(name, 1)
	} else {
		_ = key.DeleteValue(name)
	}
}

func flagIn(path, name string) bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue(name)
	return err == nil && value == 1
}

// SetBackgroundInstalled notes (or forgets) that the startup task was made.
func (in Install) SetBackgroundInstalled(installed bool) {
	in.setFlag(backgroundValue, installed)
	if !installed {
		if key, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey+in.Name, registry.SET_VALUE); err == nil {
			_ = key.DeleteValue(backgroundValue)
			key.Close()
		}
	}
}

// BackgroundInstalled: the startup task was made.
func (in Install) BackgroundInstalled() bool {
	return flagIn(in.appKey(), backgroundValue) || flagIn(uninstallKey+in.Name, backgroundValue)
}

// AskedBackground: the user was already asked whether to make the startup task.
func (in Install) AskedBackground() bool { return flagIn(in.appKey(), askedValue) }

// SetAskedBackground notes that the user was asked.
func (in Install) SetAskedBackground() { in.setFlag(askedValue, true) }

// LockFile holds path exclusively (one background program per user); release lets it go.
func LockFile(path string) (release func(), err error) {
	name, _ := windows.UTF16PtrFromString(path)
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(handle) }, nil
}

// WaitForExit waits for process pid to end, up to wait.
func WaitForExit(pid int, wait time.Duration) {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // gone already
	}
	defer windows.CloseHandle(handle)
	_, _ = windows.WaitForSingleObject(handle, uint32(wait/time.Millisecond))
}

// StartDetached starts a program that outlives this one (out of the
// startup task's job, where Windows allows it).
func StartDetached(exe string, arguments ...string) error {
	const breakawayFromJob, newProcessGroup = 0x01000000, 0x00000200
	command := exec.Command(exe, arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: breakawayFromJob | newProcessGroup}
	if err := command.Start(); err == nil {
		return nil
	}
	command = exec.Command(exe, arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: newProcessGroup}
	return command.Start()
}

// StartupTaskExists asks Task Scheduler whether the startup task is there
// (the registry note can be lost, as earlier versions kept it under their
// own Apps entry, which the Windows Installer package replaces).
func StartupTaskExists(name string) bool {
	return schtasks("/Query", "/TN", name) == nil
}

// KeepBackgroundNote moves the note that the startup task exists from where
// earlier versions kept it (their Apps entry, which the Windows Installer
// package removes) to the app's own key.
func (in Install) KeepBackgroundNote() {
	if flagIn(uninstallKey+in.Name, backgroundValue) {
		in.setFlag(backgroundValue, true)
	}
}
