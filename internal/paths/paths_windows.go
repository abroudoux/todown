//go:build windows

package paths

import (
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	getVolumePathNameW  = kernel32.NewProc("GetVolumePathNameW")
	getDiskFreeSpaceExW = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func volume(path string) (string, bool) {
	p, ok := existing(path)
	if !ok {
		return "", false
	}
	in, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, 261)
	r, _, _ := getVolumePathNameW.Call(uintptr(unsafe.Pointer(in)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return "", false
	}
	return strings.ToLower(syscall.UTF16ToString(buf)), true
}

// SameDisk reports whether a and b are on the same volume (or if unknown).
func SameDisk(a, b string) bool {
	va, oka := volume(a)
	vb, okb := volume(b)
	return !oka || !okb || va == vb
}

// FreeBytes is the free space of dir, or -1 if unknown.
func FreeBytes(dir string) int64 {
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return -1
	}
	var avail, total, free uint64
	r, _, _ := getDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
	if r == 0 {
		return -1
	}
	return int64(avail)
}
