package main

import (
	"os"
	"strconv"
	"syscall"
	"time"
)

const prSetChildSubreaper = 36 // from linux/prctl.h

// adoptOrphans makes whynot the parent of any program whose own parent ends, so
// that a test run cannot leave one behind, even if it used setsid.
func adoptOrphans() {
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0)
}

// endOrphans ends every child whynot has. Call it only when none of them is
// one that whynot still waits for. A child keeps its number until whynot
// collects it here, so this can never hit another program.
func endOrphans() {
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for {
			pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
			if err == syscall.ECHILD {
				return
			}
			if pid <= 0 && err != syscall.EINTR {
				break
			}
		}
		// The children of one that ends become whynot's, so look again after.
		killed := false
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			if parent, _, ok := process(pid); ok && parent == os.Getpid() && syscall.Kill(pid, syscall.SIGKILL) == nil {
				killed = true
			}
		}
		if !killed { // only programs that belong to someone else, such as root
			return
		}
	}
}
