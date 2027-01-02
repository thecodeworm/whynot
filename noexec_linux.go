package main

import "syscall"

const stNoexec = 0x8 // ST_NOEXEC, from linux/statfs.h

// onNoexec says whether the disk that holds a file is mounted with noexec, so
// that no program on it can start.
func onNoexec(path string) bool {
	var fs syscall.Statfs_t
	return syscall.Statfs(path, &fs) == nil && fs.Flags&stNoexec != 0
}
