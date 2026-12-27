package main

import (
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

const (
	prSetChildSubreaper = 36 // from linux/prctl.h
	waitAll             = 0  // P_ALL, from linux/wait.h
	waitAnyKind         = 0x40000000
	waitLeaveIt         = 0x01000000 // WNOWAIT: look, but do not collect
)

// adopting is set while every child whynot has must come from a test run.
var adopting bool

// adoptOrphans makes whynot the parent of any program whose own parent ends, so
// that a test run cannot leave one behind, even if it used setsid.
//
// "sleep 9 & exec whynot ..." gives whynot a child that is not its own, and
// that one can start and orphan others at any time. Nothing tells those from
// a test run's, so then whynot adopts none. With no children at the start,
// there is nothing else an orphan can come from.
func adoptOrphans() {
	// As the first program in a container, whynot is given every orphan there,
	// also of programs it did not start. They all end with the container.
	if adopting || os.Getpid() == 1 {
		return
	}
	subreaper(1) // before looking, so that none can slip in between
	if adopting = !hasChildren(); !adopting {
		subreaper(0)
	}
}

func subreaper(on uintptr) {
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, on, 0)
}

// hasChildren asks the system. A list of programs can leave some out. If it
// cannot tell, it says yes.
func hasChildren() bool {
	var info [128]byte
	_, _, err := syscall.Syscall6(syscall.SYS_WAITID, waitAll, 0, uintptr(unsafe.Pointer(&info)),
		syscall.WEXITED|syscall.WNOHANG|waitLeaveIt|waitAnyKind, 0, 0)
	return err != syscall.ECHILD
}

// endOrphans ends what a test run left behind. Call it only when whynot waits
// for none of its children. A child keeps its number until whynot collects it
// here, so this can never hit another program.
func endOrphans() {
	for end := time.Now().Add(2 * time.Second); adopting && hasChildren() && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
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
				_, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
			}
		}
		if !killed { // only programs that belong to someone else, such as root
			return
		}
	}
}
