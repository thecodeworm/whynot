//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// hasTerminals says if a test run can have a terminal.
const hasTerminals = true

// separators are what a name has when it says which folder the program is in.
const separators = "/"

func joinPath(dirs []string) string { return strings.Join(dirs, ":") }

// findProgram also returns the path a shell would run it by. A script sees that
// one as $0, so "./job.sh" must not turn into a full path.
func findProgram(name string, c Context) (typed, full string, err error) {
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(c.Cwd, p)
	}
	if strings.Contains(name, separators) {
		p := abs(name)
		if _, err := os.Stat(p); err != nil {
			return "", "", fmt.Errorf("%s: No such file or directory", name)
		}
		if !executable(p) {
			return "", "", fmt.Errorf("%s: Permission denied", name)
		}
		return name, p, nil
	}
	denied := false
	for _, d := range splitPath(searchPath(c.Env)) {
		if d == "" {
			d = "."
		}
		typed := strings.TrimSuffix(d, "/") + "/" + name
		p := abs(typed)
		if executable(p) {
			return typed, p, nil
		}
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			denied = true
		}
	}
	if denied {
		return "", "", fmt.Errorf("%s: Permission denied", name)
	}
	return "", "", fmt.Errorf("%s: command not found", name)
}

// scriptArgv is how the code given with -c is run.
func scriptArgv(c Context) []string {
	sh := c.Env["SHELL"]
	if sh == "" {
		sh = "/bin/sh"
	}
	return []string{sh, "-c", c.Script}
}

// reference is how code names a variable.
var reference = regexp.MustCompile(`"?\$(\w+|\{\w+\})"?`)

// ownVars are the variables that a test run gets without being recorded.
func ownVars(c Context) []string { return []string{"PWD=" + c.Cwd} }

func start(cmd *exec.Cmd, _ Context) error { return cmd.Start() }

// canRunCode says if a variable makes something run more code than the command.
func canRunCode(name string) bool { return runsCode.MatchString(name) }

// executable says if this account may run a file. Its permissions alone do not
// tell: they can allow it for the owner only.
func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0 && syscall.Access(p, canRun) == nil
}

// copyErr returns a stderr for the command that keeps the end of what is
// written, and a function to call once the command has finished. A separate
// tee does the copying, so a program the command leaves running can go on
// writing after whynot has exited.
func copyErr(errTail *tail) (*os.File, func(), error) {
	path := ""
	for _, p := range []string{"/usr/bin/tee", "/bin/tee", "tee"} {
		if found, err := exec.LookPath(p); err == nil {
			path = found
			break
		}
	}
	if path == "" {
		return nil, nil, errors.New("there is no tee")
	}
	in, w, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer in.Close()
	r, copied, err := os.Pipe()
	if err != nil {
		w.Close()
		return nil, nil, err
	}
	defer copied.Close()
	// tee has to outlive the closing of whynot's end, so it must ignore SIGPIPE.
	// A shell sets that for tee alone. Doing it here would leak into the command.
	tee := exec.Command("/bin/sh", "-c", `trap "" PIPE; exec "$0" -i /dev/fd/3`, path)
	tee.Stdin, tee.Stdout, tee.ExtraFiles = in, os.Stderr, []*os.File{copied}
	tee.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Ctrl-C must not stop it
	if runtime.GOOS == "freebsd" {
		// /dev/fd stops at 2 there unless fdescfs is mounted, so pass the copy
		// as fd 2. tee's own complaints go with it, not to the user.
		tee.Args[2] = `trap "" PIPE; exec "$0" -i /dev/stderr`
		tee.Stderr, tee.ExtraFiles = copied, nil
	}
	if err := tee.Start(); err != nil {
		w.Close()
		r.Close()
		return nil, nil, err
	}
	drained := make(chan struct{})
	go func() {
		_, _ = io.Copy(errTail, r)
		close(drained)
	}()
	return w, func() {
		w.Close()
		select {
		case <-drained:
		case <-time.After(time.Second): // something is still running
		}
	}, nil
}

// passedOn are the signals that record passes on to the command.
var passedOn = []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGUSR1, syscall.SIGUSR2}

// keyboard tells Ctrl-C, which a terminal sends to every program in front, from
// a signal that something sent to whynot alone. The signal itself does not say,
// so a small program waits next to whynot: a key ends it too.
type keyboard struct {
	in    *os.File
	ended chan struct{}
}

func watchKeyboard() *keyboard {
	k := &keyboard{}
	k.start()
	return k
}

func (k *keyboard) start() {
	k.in, k.ended = nil, nil
	r, w, err := os.Pipe()
	if err != nil {
		return
	}
	defer r.Close()
	cmd := exec.Command("/bin/sh", "-c", "ulimit -c 0; exec cat") // Ctrl-\ would leave a core file
	cmd.Dir, cmd.Env, cmd.Stdin = "/", []string{"PATH=/usr/bin:/bin"}, r
	if cmd.Start() != nil {
		w.Close()
		return
	}
	ended := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ended)
	}()
	k.in, k.ended = w, ended
}

// sent says if the signal that just came was a key. If it cannot tell, it says
// yes, because a command that gets Ctrl-C twice may not clean up.
func (k *keyboard) sent() bool {
	if k.in == nil {
		return true
	}
	select {
	case <-k.ended:
		k.in.Close()
		k.start() // for the next key
		return true
	case <-time.After(500 * time.Millisecond):
		return false
	}
}

func (k *keyboard) stop() {
	if k.in != nil {
		k.in.Close()
		<-k.ended
	}
}

// openTerminal makes a terminal for a test run. The command gets the slave end.
func openTerminal() (master, slave *os.File, err error) {
	if master, slave, err = pty.Open(); err != nil {
		return nil, nil, err
	}
	_ = pty.Setsize(master, &pty.Winsize{Rows: 40, Cols: 120})
	return master, slave, nil
}

// ownSession gives a test run a session of its own, and with it a process group.
// If the run has a terminal, that is the one that controls the session.
func ownSession(cmd *exec.Cmd, c Context) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	for fd, on := range c.TTY {
		if on {
			cmd.SysProcAttr.Setctty, cmd.SysProcAttr.Ctty = true, fd
			break
		}
	}
}

// runGroup returns a function that ends what is left of a test run.
func runGroup(cmd *exec.Cmd) (end func(), err error) {
	return func() {
		// The command has its own process group, so this also ends what it left
		// behind, except for programs that left the group, as setsid and daemons do.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}, nil
}

// setLimits changes whynot's own umask and open-file limit just long enough
// for the child to inherit them.
func setLimits(c Context) (func(), error) {
	old := syscall.Umask(c.Umask)
	undo := func() { syscall.Umask(old) }
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &was); err != nil {
		return undo, nil
	}
	back := func() {
		undo()
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &was)
	}
	want := was
	if c.NoFile == 0 { // unlimited, which only some systems allow, or not known
		want.Cur = want.Max
		if want.Max >= 1<<62 && syscall.Setrlimit(syscall.RLIMIT_NOFILE, &want) == nil {
			return back, nil
		}
		return undo, nil
	}
	setLimit(&want.Cur, c.NoFile)
	if want.Cur > want.Max {
		want.Cur = want.Max
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &want); err != nil {
		undo()
		return nil, fmt.Errorf("could not set the open-file limit to %d: %v", c.NoFile, err)
	}
	return back, nil
}

// setLimit exists because FreeBSD has another type for limits.
func setLimit[T int64 | uint64](to *T, n uint64) { *to = T(n) }

// canOpen says if a command run from here can get this open-file limit. It asks
// a shell, because the highest one a system allows is not in one place.
func canOpen(limit uint64) bool {
	n := limitText(limit)
	cmd := exec.Command("/bin/sh", "-c", `[ "$(ulimit -Sn)" = "$0" ] || { ulimit -Sn "$0" && [ "$(ulimit -Sn)" = "$0" ]; }`, n)
	cmd.Dir = "/"
	return cmd.Run() == nil
}

// mostFiles is the highest open-file limit this account can ask for.
func mostFiles() string {
	cmd := exec.Command("/bin/sh", "-c", "ulimit -Hn")
	cmd.Dir = "/"
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}
