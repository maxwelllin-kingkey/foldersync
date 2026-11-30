//go:build windows

package cloud

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The sync root is registered through WinRT's StorageProviderSyncRootManager,
// as OneDrive is: only a root registered this way gets File Explorer's sync
// status (a check, sync arrows, a cloud). The WinRT objects are driven
// through their COM vtables with plain syscalls, so no runtime is needed.

var (
	combase                    = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoActivateInstance     = combase.NewProc("RoActivateInstance")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
)

var (
	iidStorageFolderStatics                = windows.GUID{Data1: 0x08f327ff, Data2: 0x85d5, Data3: 0x48b9, Data4: [8]byte{0xae, 0xe9, 0x28, 0x51, 0x1e, 0x33, 0x9f, 0x9f}}
	iidAsyncInfo                           = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidStorageProviderSyncRootInfo         = windows.GUID{Data1: 0x7c1305c4, Data2: 0x99f9, Data3: 0x41ac, Data4: [8]byte{0x89, 0x04, 0xab, 0x05, 0x5d, 0x65, 0x49, 0x26}}
	iidStorageProviderSyncRootInfo2        = windows.GUID{Data1: 0xcf51b023, Data2: 0x7cf1, Data3: 0x5166, Data4: [8]byte{0xbd, 0xba, 0xef, 0xd9, 0x5f, 0x52, 0x9e, 0x31}}
	iidStorageProviderSyncRootManagerStats = windows.GUID{Data1: 0x3e99fbbf, Data2: 0x8fe3, Data3: 0x4b40, Data4: [8]byte{0xab, 0xc7, 0xf6, 0xfc, 0x3d, 0x74, 0xc9, 0x8e}}
)

// vtable slots: IUnknown (0-2), IInspectable (3-5), then each interface's methods.
const (
	slotQueryInterface = 0
	slotRelease        = 2

	slotGetFolderFromPathAsync = 6 // IStorageFolderStatics
	slotAsyncStatus            = 7 // IAsyncInfo
	slotAsyncErrorCode         = 8
	slotAsyncGetResults        = 8 // IAsyncOperation<T>

	// IStorageProviderSyncRootInfo
	slotSetID                         = 7
	slotSetPath                       = 11
	slotSetDisplayNameResource        = 13
	slotSetIconResource               = 15
	slotSetHydrationPolicy            = 17
	slotSetHydrationPolicyModifier    = 19
	slotSetPopulationPolicy           = 21
	slotSetInSyncPolicy               = 23
	slotSetHardlinkPolicy             = 25
	slotSetShowSiblingsAsGroup        = 27
	slotSetVersion                    = 29
	slotSetProtectionMode             = 31
	slotSetAllowPinning               = 33
	slotSetProviderID                 = 7 // IStorageProviderSyncRootInfo2
	slotManagerRegister               = 6 // IStorageProviderSyncRootManagerStatics
	slotManagerUnregister             = 7
	slotManagerGetInformationForPath  = 8
)

// comInterface is what a COM interface pointer points at: its vtable.
type comInterface struct {
	vtable *[64]uintptr
}

// comObject is a COM interface pointer.
type comObject = *comInterface

func call(o comObject, slot int, args ...uintptr) error {
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	code, _, _ := syscall.SyscallN(o.vtable[slot], all...)
	return hresult(code)
}

func release(o comObject) {
	if o != nil {
		_ = call(o, slotRelease)
	}
}

func query(o comObject, iid *windows.GUID) (comObject, error) {
	var out comObject
	err := call(o, slotQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, err
}

// hstring is a WinRT string.
type hstring uintptr

func newHString(value string) (hstring, error) {
	utf16, err := windows.UTF16FromString(value)
	if err != nil {
		return 0, err
	}
	var out hstring
	code, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&utf16[0])), uintptr(len(utf16)-1), uintptr(unsafe.Pointer(&out)))
	return out, hresult(code)
}

func (h hstring) free() {
	if h != 0 {
		_, _, _ = procWindowsDeleteString.Call(uintptr(h))
	}
}

func roInit() {
	// Multithreaded apartment; "already initialised" or "different mode" are fine.
	_, _, _ = procRoInitialize.Call(1)
}

func activationFactory(class string, iid *windows.GUID) (comObject, error) {
	name, err := newHString(class)
	if err != nil {
		return nil, err
	}
	defer name.free()
	var factory comObject
	code, _, _ := procRoGetActivationFactory.Call(uintptr(name), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	return factory, hresult(code)
}

func activate(class string) (comObject, error) {
	name, err := newHString(class)
	if err != nil {
		return nil, err
	}
	defer name.free()
	var instance comObject
	code, _, _ := procRoActivateInstance.Call(uintptr(name), uintptr(unsafe.Pointer(&instance)))
	return instance, hresult(code)
}

// await waits for a WinRT async operation and returns its result.
func await(operation comObject) (comObject, error) {
	info, err := query(operation, &iidAsyncInfo)
	if err != nil {
		return nil, err
	}
	defer release(info)
	deadline := time.Now().Add(30 * time.Second)
	for {
		var status int32
		if err := call(info, slotAsyncStatus, uintptr(unsafe.Pointer(&status))); err != nil {
			return nil, err
		}
		switch status {
		case 0: // started
			if time.Now().After(deadline) {
				return nil, errors.New("winrt: operation timed out")
			}
			time.Sleep(10 * time.Millisecond)
			continue
		case 1: // completed
			var result comObject
			err := call(operation, slotAsyncGetResults, uintptr(unsafe.Pointer(&result)))
			return result, err
		default:
			var code int32
			_ = call(info, slotAsyncErrorCode, uintptr(unsafe.Pointer(&code)))
			return nil, fmt.Errorf("winrt: operation failed: %w", hresult(uintptr(uint32(code))))
		}
	}
}

func storageFolder(path string) (comObject, error) {
	statics, err := activationFactory("Windows.Storage.StorageFolder", &iidStorageFolderStatics)
	if err != nil {
		return nil, err
	}
	defer release(statics)
	name, err := newHString(path)
	if err != nil {
		return nil, err
	}
	defer name.free()
	var operation comObject
	if err := call(statics, slotGetFolderFromPathAsync, uintptr(name), uintptr(unsafe.Pointer(&operation))); err != nil {
		return nil, err
	}
	defer release(operation)
	return await(operation)
}

// SyncRootID is the id a sync root is registered under: provider!user SID!account.
func SyncRootID(provider, account string) (string, error) {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return provider + "!" + user.User.Sid.String() + "!" + account, nil
}

// RootInfo describes a sync root to register.
type RootInfo struct {
	ID          string // SyncRootID(...)
	Path        string
	DisplayName string // shown in File Explorer's navigation pane
	Icon        string // "C:\\path\\app.exe,0" or a system resource
	Version     string
}

// RegisterShell registers a sync root the way File Explorer recognises
// (StorageProviderSyncRootManager.Register). Registering again updates it.
func RegisterShell(root RootInfo) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	roInit()
	folder, err := storageFolder(root.Path)
	if err != nil {
		return fmt.Errorf("folder: %w", err)
	}
	defer release(folder)
	instance, err := activate("Windows.Storage.Provider.StorageProviderSyncRootInfo")
	if err != nil {
		return fmt.Errorf("sync root info: %w", err)
	}
	defer release(instance)
	info, err := query(instance, &iidStorageProviderSyncRootInfo)
	if err != nil {
		return err
	}
	defer release(info)
	setString := func(slot int, value string) error {
		text, err := newHString(value)
		if err != nil {
			return err
		}
		defer text.free()
		return call(info, slot, uintptr(text))
	}
	steps := []func() error{
		func() error { return setString(slotSetID, root.ID) },
		func() error { return call(info, slotSetPath, uintptr(unsafe.Pointer(folder))) },
		func() error { return setString(slotSetDisplayNameResource, root.DisplayName) },
		func() error { return setString(slotSetIconResource, root.Icon) },
		func() error { return call(info, slotSetHydrationPolicy, 2) },            // Full
		func() error { return call(info, slotSetHydrationPolicyModifier, 0) },    // None
		func() error { return call(info, slotSetPopulationPolicy, 2) },           // AlwaysFull: the app creates every placeholder
		func() error { return call(info, slotSetInSyncPolicy, 0) },               // Default
		func() error { return call(info, slotSetHardlinkPolicy, 0) },             // None
		func() error { return call(info, slotSetShowSiblingsAsGroup, 0) },        // false
		func() error { return setString(slotSetVersion, root.Version) },
		func() error { return call(info, slotSetProtectionMode, 1) },             // Personal
		func() error { return call(info, slotSetAllowPinning, 0) },               // every file is kept on the device
	}
	for index, step := range steps {
		if err := step(); err != nil {
			return fmt.Errorf("sync root info step %d: %w", index, err)
		}
	}
	if info2, err := query(instance, &iidStorageProviderSyncRootInfo2); err == nil {
		// A GUID is passed by value: on x64 it goes by reference to a copy.
		id := providerID
		_ = call(info2, slotSetProviderID, uintptr(unsafe.Pointer(&id)))
		release(info2)
	}
	manager, err := activationFactory("Windows.Storage.Provider.StorageProviderSyncRootManager", &iidStorageProviderSyncRootManagerStats)
	if err != nil {
		return fmt.Errorf("sync root manager: %w", err)
	}
	defer release(manager)
	if err := call(manager, slotManagerRegister, uintptr(unsafe.Pointer(info))); err != nil {
		return fmt.Errorf("register: %w", err)
	}
	return nil
}

// UnregisterShell removes a sync root registered with RegisterShell (the files stay).
func UnregisterShell(id string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	roInit()
	manager, err := activationFactory("Windows.Storage.Provider.StorageProviderSyncRootManager", &iidStorageProviderSyncRootManagerStats)
	if err != nil {
		return err
	}
	defer release(manager)
	text, err := newHString(id)
	if err != nil {
		return err
	}
	defer text.free()
	return call(manager, slotManagerUnregister, uintptr(text))
}

var _ = slotManagerGetInformationForPath
