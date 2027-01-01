//go:build unix

package main

import (
	"os"
	"syscall"
)

func environ() []string { return os.Environ() }

// openToWrite opens a file that is already there. It refuses to open a link,
// unless follow is set.
func openToWrite(path string, follow bool) (*os.File, error) {
	flags := os.O_WRONLY | os.O_CREATE
	if !follow {
		flags |= syscall.O_NOFOLLOW
	}
	return os.OpenFile(path, flags, 0o600)
}

// keepOwner gives a new file to whoever owned the old one. Only root can, so for
// anyone else it does not matter if this fails.
func keepOwner(f *os.File, old os.FileInfo) error {
	sys := old.Sys().(*syscall.Stat_t)
	if err := f.Chown(int(sys.Uid), int(sys.Gid)); os.Geteuid() == 0 {
		return err
	}
	return nil
}

// mine says if an open file belongs to this account.
func mine(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && ownedByMe(st)
}

func ownedByMe(st os.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Geteuid()
}

// closeToOthers makes the folder with recordings private, if it was made with
// open permissions. A folder that also holds other things is left alone:
// WHYNOT_DIR could be /tmp or a home folder.
func closeToOthers(dir string) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || !ownedByMe(st) || st.Mode().Perm()&0o077 == 0 || st.Mode()&os.ModeSticky != 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !ownName(e.Name()) && e.Name() != ".DS_Store" {
			return
		}
	}
	_ = os.Chmod(dir, 0o700)
}
