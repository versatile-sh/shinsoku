package fingerprint

import (
	iofs "io/fs"
	"syscall"
	"time"
	"unsafe"
)

var procGetFileInformationByHandleEx = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileInformationByHandleEx")

const (
	fileBasicInfoClass = 0
	fileReadAttributes = 0x80
)

type fileBasicInfo struct {
	creation, lastAccess, lastWrite, change int64
	attributes                              uint32
	_                                       uint32
}

func openAttributes(path string, info iofs.FileInfo) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	flags := uint32(syscall.FILE_FLAG_BACKUP_SEMANTICS)
	if info.Mode()&iofs.ModeSymlink != 0 {
		flags |= syscall.FILE_FLAG_OPEN_REPARSE_POINT
	}
	share := uint32(syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE)
	return syscall.CreateFile(p, fileReadAttributes, share, nil, syscall.OPEN_EXISTING, flags, 0)
}

func changeOf(h syscall.Handle) (int64, bool) {
	var b fileBasicInfo
	ok, _, _ := procGetFileInformationByHandleEx.Call(uintptr(h), fileBasicInfoClass, uintptr(unsafe.Pointer(&b)), unsafe.Sizeof(b))
	if ok == 0 || b.change == 0 {
		return 0, false
	}
	ft := syscall.Filetime{LowDateTime: uint32(b.change), HighDateTime: uint32(b.change >> 32)}
	return ft.Nanoseconds(), true
}

func changeTime(path string, info iofs.FileInfo) (time.Time, bool) {
	h, err := openAttributes(path, info)
	if err != nil {
		return time.Time{}, false
	}
	defer func() { _ = syscall.CloseHandle(h) }()
	ns, ok := changeOf(h)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(0, ns), true
}

func stampOf(path string, info iofs.FileInfo) (stamp, bool) {
	if !info.Mode().IsRegular() {
		return stamp{}, false
	}
	h, err := openAttributes(path, info)
	if err != nil {
		return stamp{}, false
	}
	defer func() { _ = syscall.CloseHandle(h) }()
	var d syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &d) != nil {
		return stamp{}, false
	}
	change, ok := changeOf(h)
	if !ok {
		return stamp{}, false
	}
	return stamp{
		dev: uint64(d.VolumeSerialNumber), ino: uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow), mode: uint64(info.Mode()),
		size: int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow), mtime: d.LastWriteTime.Nanoseconds(), ctime: change,
	}, true
}
