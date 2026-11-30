//go:build windows

// Package cloud puts a synced folder under the Windows Cloud Files API
// (cldapi.dll): files from other devices appear as placeholders before
// their content arrives, and File Explorer shows each file's sync state.
// Pure syscalls, no cgo: the structures below follow cfapi.h for x64.
package cloud

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	cldapi                  = windows.NewLazySystemDLL("cldapi.dll")
	procRegisterSyncRoot    = cldapi.NewProc("CfRegisterSyncRoot")
	procUnregisterSyncRoot  = cldapi.NewProc("CfUnregisterSyncRoot")
	procConnectSyncRoot     = cldapi.NewProc("CfConnectSyncRoot")
	procDisconnectSyncRoot  = cldapi.NewProc("CfDisconnectSyncRoot")
	procCreatePlaceholders  = cldapi.NewProc("CfCreatePlaceholders")
	procConvertToPlaceholde = cldapi.NewProc("CfConvertToPlaceholder")
	procSetInSyncState      = cldapi.NewProc("CfSetInSyncState")
	procGetPlaceholderInfo  = cldapi.NewProc("CfGetPlaceholderInfo")
)

// Available: this Windows has the Cloud Files API (Windows 10 1709 and later).
func Available() bool { return cldapi.Load() == nil && procRegisterSyncRoot.Find() == nil }

type syncRegistration struct {
	StructSize             uint32
	_                      uint32
	ProviderName           *uint16
	ProviderVersion        *uint16
	SyncRootIdentity       unsafe.Pointer
	SyncRootIdentityLength uint32
	_                      uint32
	FileIdentity           unsafe.Pointer
	FileIdentityLength     uint32
	_                      uint32
	ProviderID             windows.GUID
}

type syncPolicies struct {
	StructSize            uint32
	HydrationPrimary      uint16
	HydrationModifier     uint16
	PopulationPrimary     uint16
	PopulationModifier    uint16
	InSync                uint32
	HardLink              uint32
	PlaceholderManagement uint32
}

const (
	hydrationFull        = 2
	populationAlwaysFull = 3
	inSyncTrackAll       = 0x00ffffff
	registerFlagUpdate   = 0x1
	registerMarkInSync   = 0x4

	placeholderMarkInSync  = 0x2
	convertMarkInSync      = 0x1
	inSyncStateNotInSync   = 0
	inSyncStateInSync      = 1
	callbackTypeNone       = 0xffffffff
	callbackTypeFetchData  = 0
	connectFlagFullPath    = 0x4
	fileAttributeNormal    = 0x80
	fileAttributeDirectory = 0x10
)

type basicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32
}

type fsMetadata struct {
	BasicInfo basicInfo
	FileSize  int64
}

type placeholderCreateInfo struct {
	RelativeFileName   *uint16
	FsMetadata         fsMetadata
	FileIdentity       unsafe.Pointer
	FileIdentityLength uint32
	Flags              uint32
	Result             int32
	_                  uint32
	CreateUsn          int64
}

type callbackRegistration struct {
	Type     uint32
	_        uint32
	Callback uintptr
}

func hresult(code uintptr) error {
	if int32(code) >= 0 {
		return nil
	}
	return fmt.Errorf("cloud files: 0x%08x %w", uint32(code), syscall.Errno(code&0xffff))
}

// providerID identifies this app to the Cloud Files API.
var providerID = windows.GUID{Data1: 0x6a1c1f20, Data2: 0x5d3b, Data3: 0x4b7e, Data4: [8]byte{0x9a, 0x51, 0x2f, 0x0c, 0x8e, 0x77, 0x31, 0x44}}

// Register makes folder a sync root (idempotent: registering again updates it).
func Register(folder, providerName, version string) error {
	if !Available() {
		return errors.New("cloud files: not available on this Windows")
	}
	path, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return err
	}
	name, _ := windows.UTF16PtrFromString(providerName)
	ver, _ := windows.UTF16PtrFromString(version)
	identity := []byte(providerName)
	registration := syncRegistration{
		ProviderName: name, ProviderVersion: ver,
		SyncRootIdentity: unsafe.Pointer(&identity[0]), SyncRootIdentityLength: uint32(len(identity)),
		ProviderID: providerID,
	}
	registration.StructSize = uint32(unsafe.Sizeof(registration))
	policies := syncPolicies{HydrationPrimary: hydrationFull, PopulationPrimary: populationAlwaysFull, InSync: inSyncTrackAll}
	policies.StructSize = uint32(unsafe.Sizeof(policies))
	code, _, _ := procRegisterSyncRoot.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&registration)), uintptr(unsafe.Pointer(&policies)), registerFlagUpdate|registerMarkInSync)
	return hresult(code)
}

// Unregister removes folder from the Cloud Files API (the files stay).
func Unregister(folder string) error {
	path, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return err
	}
	code, _, _ := procUnregisterSyncRoot.Call(uintptr(unsafe.Pointer(path)))
	return hresult(code)
}

// CreatePlaceholder makes name (in dir, which must be inside a sync root) a
// placeholder: it shows with its size and time but holds no content yet,
// and File Explorer marks it as not yet synced.
func CreatePlaceholder(dir, name string, size int64, modified time.Time, identity []byte) error {
	base, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	relative, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	if len(identity) == 0 {
		identity = []byte(name)
	}
	stamp := windows.NsecToFiletime(modified.UnixNano())
	when := int64(stamp.HighDateTime)<<32 | int64(stamp.LowDateTime)
	info := placeholderCreateInfo{
		RelativeFileName: relative,
		FsMetadata: fsMetadata{
			BasicInfo: basicInfo{CreationTime: when, LastAccessTime: when, LastWriteTime: when, ChangeTime: when, FileAttributes: fileAttributeNormal},
			FileSize:  size,
		},
		FileIdentity: unsafe.Pointer(&identity[0]), FileIdentityLength: uint32(len(identity)),
	}
	var processed uint32
	code, _, _ := procCreatePlaceholders.Call(uintptr(unsafe.Pointer(base)), uintptr(unsafe.Pointer(&info)), 1, 0, uintptr(unsafe.Pointer(&processed)))
	if err := hresult(code); err != nil {
		return err
	}
	return hresult(uintptr(uint32(info.Result)))
}

func openForSync(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	flags := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		flags = windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	return windows.CreateFile(name, windows.GENERIC_READ|windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, flags, 0)
}

// Convert turns a full file (or folder) already in the sync root into a
// placeholder that keeps its content; inSync marks it synced at once.
func Convert(path string, inSync bool) error {
	handle, err := openForSync(path)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	identity := []byte(filepath.Base(path))
	flags := uintptr(0)
	if inSync {
		flags = convertMarkInSync
	}
	code, _, _ := procConvertToPlaceholde.Call(uintptr(handle), uintptr(unsafe.Pointer(&identity[0])), uintptr(len(identity)), flags, 0, 0)
	return hresult(code)
}

// SetInSync marks a placeholder synced (a check in File Explorer) or not (sync arrows).
func SetInSync(path string, inSync bool) error {
	handle, err := openForSync(path)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	state := uintptr(inSyncStateNotInSync)
	if inSync {
		state = inSyncStateInSync
	}
	code, _, _ := procSetInSyncState.Call(uintptr(handle), state, 0, 0)
	return hresult(code)
}

// State describes a file under a sync root.
type State struct {
	// Placeholder: the Cloud Files API tracks the file.
	Placeholder bool
	// InSync: synced (a check in File Explorer); otherwise sync arrows.
	InSync bool
	// Dehydrated: the content is not on this disk yet.
	Dehydrated bool
}

// placeholderBasicInfo is CF_PLACEHOLDER_BASIC_INFO up to its identity.
type placeholderBasicInfo struct {
	PinState           uint32
	InSyncState        uint32
	FileID             int64
	SyncRootFileID     int64
	FileIdentityLength uint32
	FileIdentity       [256]byte
}

// StateOf reads a file's placeholder state. The reparse data that carries it
// is hidden from ordinary programs, so it is asked of the Cloud Files API.
func StateOf(path string) (State, error) {
	handle, err := openForSync(path)
	if err != nil {
		return State{}, err
	}
	defer windows.CloseHandle(handle)
	var info placeholderBasicInfo
	var returned uint32
	code, _, _ := procGetPlaceholderInfo.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), uintptr(unsafe.Pointer(&returned)))
	if uint32(code) == 0x80070178 { // ERROR_NOT_A_CLOUD_FILE
		return State{}, nil
	}
	if err := hresult(code); err != nil && uint32(code) != 0x800700ea { // more data: the identity was longer
		return State{}, err
	}
	state := State{Placeholder: true, InSync: info.InSyncState == inSyncStateInSync}
	name, _ := windows.UTF16PtrFromString(path)
	if attributes, err := windows.GetFileAttributes(name); err == nil {
		state.Dehydrated = attributes&0x400000 != 0 || attributes&windows.FILE_ATTRIBUTE_OFFLINE != 0
	}
	return state, nil
}

var _ = procConnectSyncRoot
var _ = procDisconnectSyncRoot
