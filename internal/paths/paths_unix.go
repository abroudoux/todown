//go:build !windows

package paths

import "syscall"

// SameDisk reports whether a and b are on the same volume (or if unknown).
func SameDisk(a, b string) bool {
	da, oka := dev(a)
	db, okb := dev(b)
	return !oka || !okb || da == db
}

func dev(path string) (uint64, bool) {
	p, ok := existing(path)
	if !ok {
		return 0, false
	}
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

// FreeBytes is the free space of dir, or -1 if unknown.
func FreeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
