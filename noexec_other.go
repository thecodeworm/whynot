//go:build unix && !linux

package main

import "syscall"

const mntNoexec = 0x4 // MNT_NOEXEC, from sys/mount.h on macOS

// onNoexec says whether the disk that holds a file is mounted with noexec, so
// that no program on it can start.
func onNoexec(path string) bool {
	var fs syscall.Statfs_t
	return syscall.Statfs(path, &fs) == nil && fs.Flags&mntNoexec != 0
}
