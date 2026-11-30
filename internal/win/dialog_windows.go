//go:build windows

package win

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                    = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	procCoUninitialize       = ole32.NewProc("CoUninitialize")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	procCoCreateInstance     = ole32.NewProc("CoCreateInstance")
	procShellExecute         = shell32.NewProc("ShellExecuteW")
	procSHCreateItemFromPath = shell32.NewProc("SHCreateItemFromParsingName")
)

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

// comInterface is what a COM interface pointer points at: its vtable.
type comInterface struct {
	vtable *[64]uintptr
}

func vcall(o *comInterface, slot int, args ...uintptr) uintptr {
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	code, _, _ := syscall.SyscallN(o.vtable[slot], all...)
	return code
}

func comRelease(o *comInterface) {
	if o != nil {
		vcall(o, 2)
	}
}

// The slots of IFileOpenDialog (IUnknown, IModalWindow, IFileDialog), IShellItem and IShellItemArray used here.
const (
	slotShow            = 3
	slotSetOptions      = 9
	slotGetOptions      = 10
	slotSetFolder       = 12
	slotSetTitle        = 17
	slotGetResult       = 20
	slotGetResults      = 27
	slotItemDisplayName = 5
	slotArrayCount      = 7
	slotArrayItemAt     = 8

	fosPickFolders      = 0x20
	fosForceFileSystem  = 0x40
	fosAllowMultiSelect = 0x200
	fosPathMustExist    = 0x800
	fosFileMustExist    = 0x1000
	sigdnFileSysPath    = 0x80058000
)

// dialogOwner is the window pickers belong to (they open in front of it, and it waits for them).
var dialogOwner atomic.Uintptr

// SetDialogOwner makes the folder and file pickers belong to a window (0: none).
func SetDialogOwner(hwnd uintptr) { dialogOwner.Store(hwnd) }

func itemPath(item *comInterface) string {
	var text *uint16
	if vcall(item, slotItemDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&text))) != 0 || text == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(text)))
	return windows.UTF16PtrToString(text)
}

// pick shows Windows' Open dialog (folders or files) and returns the chosen paths.
func pick(title, dir string, folders, many bool) ([]string, bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInitializeEx.Call(0, 0x2) // single-threaded apartment, as the dialog requires
	defer procCoUninitialize.Call()
	var dialog *comInterface
	if hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, 1 /* CLSCTX_INPROC_SERVER */, uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dialog))); hr != 0 || dialog == nil {
		return nil, false
	}
	defer comRelease(dialog)
	var options uint32
	vcall(dialog, slotGetOptions, uintptr(unsafe.Pointer(&options)))
	options |= fosForceFileSystem | fosPathMustExist
	if folders {
		options |= fosPickFolders
	} else {
		options |= fosFileMustExist
	}
	if many {
		options |= fosAllowMultiSelect
	}
	vcall(dialog, slotSetOptions, uintptr(options))
	text, _ := windows.UTF16PtrFromString(title)
	vcall(dialog, slotSetTitle, uintptr(unsafe.Pointer(text)))
	if dir != "" {
		path, _ := windows.UTF16PtrFromString(dir)
		var folder *comInterface
		if hr, _, _ := procSHCreateItemFromPath.Call(uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&folder))); hr == 0 && folder != nil {
			vcall(dialog, slotSetFolder, uintptr(unsafe.Pointer(folder)))
			comRelease(folder)
		}
	}
	owner := dialogOwner.Load()
	if vcall(dialog, slotShow, owner) != 0 {
		return nil, false // cancelled
	}
	var paths []string
	if many {
		var items *comInterface
		if vcall(dialog, slotGetResults, uintptr(unsafe.Pointer(&items))) != 0 || items == nil {
			return nil, false
		}
		defer comRelease(items)
		var count uint32
		vcall(items, slotArrayCount, uintptr(unsafe.Pointer(&count)))
		for i := uint32(0); i < count; i++ {
			var item *comInterface
			if vcall(items, slotArrayItemAt, uintptr(i), uintptr(unsafe.Pointer(&item))) == 0 && item != nil {
				if path := itemPath(item); path != "" {
					paths = append(paths, path)
				}
				comRelease(item)
			}
		}
	} else {
		var item *comInterface
		if vcall(dialog, slotGetResult, uintptr(unsafe.Pointer(&item))) != 0 || item == nil {
			return nil, false
		}
		if path := itemPath(item); path != "" {
			paths = append(paths, path)
		}
		comRelease(item)
	}
	return paths, len(paths) > 0
}

// PickFolder shows Windows' folder picker; ok is false if the user cancelled.
func PickFolder(title string) (string, bool) {
	paths, ok := pick(title, "", true, false)
	if !ok {
		return "", false
	}
	return paths[0], true
}

// PickFiles shows Windows' file picker, several files allowed, starting in
// dir; ok is false if the user cancelled.
func PickFiles(title, dir string) ([]string, bool) {
	return pick(title, dir, false, true)
}

// Open opens a folder in File Explorer, or a web address in the default browser.
func Open(target string) {
	verb, _ := windows.UTF16PtrFromString("open")
	file, _ := windows.UTF16PtrFromString(target)
	procShellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
}
