package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// tail keeps only the end of what is written to it.
type tail struct {
	mu  sync.Mutex
	buf []byte
	cut bool
}

// Some programs print pages of help after an error.
const tailSize = 16 * 1024

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > tailSize {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-tailSize:]...)
		t.cut = true
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buf
	if t.cut { // the first line is half a line, which could be half a secret
		_, b, _ = bytes.Cut(b, []byte("\n"))
	}
	return string(bytes.ToValidUTF8(b, []byte("?")))
}

func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// lookPath finds a program the way a shell in that context would.
func lookPath(name, path, cwd string) (string, error) {
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(cwd, p)
	}
	if strings.Contains(name, "/") {
		p := abs(name)
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("%s: No such file or directory", name)
		}
		if !executable(p) {
			return "", fmt.Errorf("%s: Permission denied", name)
		}
		return p, nil
	}
	for _, d := range strings.Split(path, ":") {
		if p := filepath.Join(abs(d), name); executable(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: command not found", name)
}

func (c Context) argv() []string {
	if c.Script == "" {
		return c.Argv
	}
	sh := c.Env["SHELL"]
	if sh == "" {
		sh = "/bin/sh"
	}
	return []string{sh, "-c", c.Script}
}

func resolve(c Context) (string, error) {
	if !c.hasCommand() {
		return "", errors.New("there is no command")
	}
	return lookPath(c.argv()[0], c.Env["PATH"], c.Cwd)
}

func startCode(err error) int {
	if strings.Contains(err.Error(), "ermission denied") {
		return 126
	}
	return 127
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return 1
}

// plainScriptShell is what runs a script that has no #! line. Bash runs it
// itself, and most others hand it to /bin/sh, so the same file can work in a
// terminal and fail in cron.
func (c Context) plainScriptShell() string {
	switch sh := c.Env["SHELL"]; filepath.Base(sh) {
	case "bash", "dash", "ksh":
		if executable(sh) {
			return sh
		}
	}
	return "/bin/sh"
}

func startCmd(c Context, build func(path string, args []string) *exec.Cmd, path string) (*exec.Cmd, error) {
	args := c.argv()
	cmd := build(path, args)
	err := cmd.Start()
	if errors.Is(err, syscall.ENOEXEC) {
		sh := c.plainScriptShell()
		cmd = build(sh, append([]string{filepath.Base(sh), path}, args[1:]...))
		err = cmd.Start()
	}
	return cmd, err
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

// record runs the command normally, without changing what it sees, and
// returns what happened.
func record(s *Snapshot) {
	start := time.Now()
	path, err := resolve(s.Context)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		s.ExitCode, s.Stderr = startCode(err), err.Error()
		return
	}
	errTail := &tail{}
	stderr, finish := os.Stderr, func() {}
	// Copying stderr would stop it being a terminal, so only do it when it is not one.
	if !s.Context.TTY[2] {
		if w, f, err := copyErr(errTail); err == nil {
			stderr, finish = w, f
		}
	}
	build := func(p string, args []string) *exec.Cmd {
		cmd := exec.Command(p)
		cmd.Args = args
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, stderr
		return cmd
	}
	sig := make(chan os.Signal, 4)
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGUSR1, syscall.SIGUSR2} {
		if !signal.Ignored(s) { // nohup makes the command ignore a signal too, so keep that
			signal.Notify(sig, s)
		}
	}
	defer signal.Stop(sig)
	// In a terminal, Ctrl-C and Ctrl-\ already reach the command. Without one,
	// as when a CI job is cancelled, only whynot gets the signal.
	keyboard := false
	if tty, err := os.Open("/dev/tty"); err == nil {
		keyboard = true
		tty.Close()
	}
	cmd, err := startCmd(s.Context, build, path)
	if err != nil {
		finish()
		fmt.Fprintln(os.Stderr, err)
		s.ExitCode, s.Stderr = startCode(err), err.Error()
		return
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case x := <-sig:
				if !keyboard || (x != syscall.SIGINT && x != syscall.SIGQUIT) {
					_ = cmd.Process.Signal(x)
				}
			case <-done:
				return
			}
		}
	}()
	s.ExitCode = exitCode(cmd.Wait())
	close(done)
	finish()
	s.DurationMS = time.Since(start).Milliseconds()
	s.Stderr = errTail.String()
}

// Result is the outcome of one experiment.
type Result struct {
	Code     int
	Output   string
	TimedOut bool
	Problem  string // whynot could not set this run up
}

func (r Result) passed() bool { return r.Code == 0 && !r.TimedOut && r.Problem == "" }

// replay runs the command in a recreated context, with its output captured.
// Any input is typed into the terminal, for commands that ask questions.
func replay(parent context.Context, c Context, timeout time.Duration, input []string) Result {
	path, err := resolve(c)
	if err != nil {
		return Result{Code: startCode(err), Output: err.Error()}
	}
	if st, err := os.Stat(c.Cwd); err != nil || !st.IsDir() {
		return Result{Code: 1, Problem: "folder does not exist here: " + c.Cwd}
	}
	env := make([]string, 0, len(c.Env)+1)
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	env = append(env, "PWD="+c.Cwd)

	out := &tail{}
	var master, slave *os.File
	anyTTY := c.TTY[0] || c.TTY[1] || c.TTY[2]
	if anyTTY {
		if master, slave, err = pty.Open(); err != nil {
			return Result{Code: 1, Problem: "could not create a terminal: " + err.Error()}
		}
		defer master.Close()
		_ = pty.Setsize(master, &pty.Winsize{Rows: 40, Cols: 120})
	}
	build := func(p string, args []string) *exec.Cmd {
		cmd := exec.Command(p)
		cmd.Args, cmd.Dir, cmd.Env = args, c.Cwd, env
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.WaitDelay = 500 * time.Millisecond
		cmd.Stdout, cmd.Stderr = out, out
		if c.TTY[1] {
			cmd.Stdout = slave
		}
		if c.TTY[2] {
			cmd.Stderr = slave
		}
		if c.TTY[0] {
			cmd.Stdin = slave
		}
		for fd, on := range c.TTY {
			if on {
				cmd.SysProcAttr.Setctty, cmd.SysProcAttr.Ctty = true, fd
				break
			}
		}
		return cmd
	}

	restore, err := setLimits(c)
	if err != nil {
		if slave != nil {
			slave.Close()
		}
		return Result{Code: 1, Problem: err.Error()}
	}
	cmd, err := startCmd(c, build, path)
	restore()
	if slave != nil {
		slave.Close()
	}
	if err != nil {
		return Result{Code: startCode(err), Output: err.Error()}
	}
	if master != nil && c.TTY[0] && len(input) > 0 {
		go func() { _, _ = io.WriteString(master, strings.Join(input, "\n")+"\n") }()
	}
	drained := make(chan struct{})
	go func() {
		if master != nil {
			_, _ = io.Copy(out, master)
		}
		close(drained)
	}()
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	r := Result{}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err = <-waited:
	case <-timer.C:
		r.TimedOut = true
	case <-parent.Done():
		r.Problem = "stopped"
	}
	// The command has its own process group, so this also ends anything it left behind.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if r.TimedOut || r.Problem != "" {
		err = <-waited
	}
	select {
	case <-drained:
	case <-time.After(300 * time.Millisecond):
	}
	if !errors.Is(err, exec.ErrWaitDelay) {
		r.Code = exitCode(err)
	}
	r.Output = out.String()
	return r
}

// setLimits changes whynot's own umask and open-file limit just long enough
// for the child to inherit them.
func setLimits(c Context) (func(), error) {
	old := syscall.Umask(c.Umask)
	undo := func() { syscall.Umask(old) }
	if c.NoFile == 0 {
		return undo, nil
	}
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &was); err != nil {
		return undo, nil
	}
	want := was
	want.Cur = c.NoFile
	if want.Cur > want.Max {
		want.Cur = want.Max
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &want); err != nil {
		undo()
		return nil, fmt.Errorf("could not set the open-file limit to %d: %v", c.NoFile, err)
	}
	return func() {
		undo()
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &was)
	}, nil
}
