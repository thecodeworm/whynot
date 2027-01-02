package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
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

// splitPath splits PATH, or another list of folders, for this system.
func splitPath(s string) []string { return splitPathOf(runtime.GOOS, s) }

// splitPathOf splits it the way the system does that it was recorded on, which
// can be another one than this.
func splitPathOf(goos, s string) []string {
	if goos == "" { // a recording that does not say
		goos = runtime.GOOS
	}
	if goos != "windows" {
		return strings.Split(s, ":") // an empty part means the current folder
	}
	// A folder can be in quotes, with a ; in its name. Empty parts mean nothing.
	var parts []string
	start, quoted := 0, false
	for i := 0; i <= len(s); i++ {
		switch {
		case i < len(s) && s[i] == '"':
			quoted = !quoted
		case i == len(s) || (s[i] == ';' && !quoted):
			if p := s[start:i]; strings.Trim(p, `" `) != "" {
				parts = append(parts, p)
			}
			start = i + 1
		}
	}
	return parts
}

// lookPath finds a program the way a shell in that context would.
func lookPath(name string, c Context) (string, error) {
	_, full, err := findProgram(name, c)
	return full, err
}

func (c Context) argv() []string {
	if c.Script == "" {
		return c.Argv
	}
	return scriptArgv(c)
}

// resolve returns the full path of the program a command runs.
func resolve(c Context) (string, error) {
	_, full, err := program(c)
	return full, err
}

func program(c Context) (typed, full string, err error) {
	if !c.hasCommand() {
		return "", "", errors.New("there is no command")
	}
	return findProgram(c.argv()[0], c)
}

func startCode(err error) int {
	// Shells say 127 when nothing is there, and 126 when it is but cannot run.
	// The replay limit helper returns raw syscall errors, not os.PathError.
	var start *os.PathError
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) ||
		errors.Is(err, errBinary) || strings.Contains(err.Error(), "ermission denied") ||
		(errors.As(err, &start) && !errors.Is(err, os.ErrNotExist)) {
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

var errBinary = errors.New("cannot run this program: it is damaged, or made for another kind of machine")

// isBinary tells a program from a script with no #! line, the way shells do: a
// script has no zero byte in its first line.
func isBinary(path string) bool {
	f, err := openRegular(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 256)
	n, _ := io.ReadFull(f, b)
	first, _, _ := bytes.Cut(b[:n], []byte("\n"))
	return bytes.IndexByte(first, 0) >= 0
}

// startCmd starts the command. path is how a shell would run it: it can be
// relative to the folder the command starts in.
func startCmd(c Context, build func(path string, args []string) *exec.Cmd, path string) (*exec.Cmd, error) {
	args := c.argv()
	cmd := build(path, args)
	err := start(cmd, c)
	if errors.Is(err, syscall.ENOEXEC) {
		if full, err := resolve(c); err == nil && isBinary(full) {
			return cmd, fmt.Errorf("%s: %w", args[0], errBinary)
		}
		sh := c.plainScriptShell()
		if strings.HasPrefix(path, "-") { // not an option for the shell
			path = "./" + path
		}
		cmd = build(sh, append([]string{filepath.Base(sh), path}, args[1:]...))
		err = cmd.Start()
	}
	return cmd, err
}

// record runs the command normally, without changing what it sees, and
// returns what happened.
func record(s *Snapshot) {
	start := time.Now()
	path, _, err := program(s.Context)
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
	for _, s := range passedOn {
		if !signal.Ignored(s) { // nohup makes the command ignore a signal too, so keep that
			signal.Notify(sig, s)
		}
	}
	defer signal.Stop(sig)
	// In a terminal, Ctrl-C and Ctrl-\ already reach the command. Without one,
	// as when a CI job is cancelled, only whynot gets the signal.
	var keys *keyboard
	if tty, err := os.Open("/dev/tty"); err == nil {
		tty.Close()
		keys = watchKeyboard()
		defer keys.stop()
	}
	cmd, err := startCmd(s.Context, build, path)
	if err != nil {
		finish()
		fmt.Fprintln(os.Stderr, err)
		s.ExitCode, s.Stderr = startCode(err), err.Error()
		return
	}
	done, idle := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(idle)
		for {
			select {
			case x := <-sig:
				if (x == syscall.SIGINT || x == syscall.SIGQUIT) && keys != nil && keys.sent() {
					continue
				}
				_ = cmd.Process.Signal(x)
			case <-done:
				return
			}
		}
	}()
	s.ExitCode = exitCode(cmd.Wait())
	close(done)
	<-idle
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
func replay(parent context.Context, c Context, timeout time.Duration, input []string, stdin []byte) Result {
	path, fullPath, err := program(c)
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
	env = append(env, ownVars(c)...)

	out := &tail{}
	var master, slave *os.File
	anyTTY := c.TTY[0] || c.TTY[1] || c.TTY[2]
	if anyTTY {
		if master, slave, err = openTerminal(); err != nil {
			return Result{Code: 1, Problem: "could not create a terminal: " + err.Error()}
		}
		defer master.Close()
	}
	build := func(p string, args []string) *exec.Cmd {
		cmd := exec.Command(p)
		cmd.Args, cmd.Dir, cmd.Env = args, c.Cwd, env
		ownSession(cmd, c)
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
		} else if len(stdin) > 0 {
			cmd.Stdin = bytes.NewReader(stdin)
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
	adoptOrphans()
	var cmd *exec.Cmd
	if supportsResourceLimits && c.Limits.any() {
		cmd, err = startCmdWithLimits(c, build, path, fullPath, env)
	} else {
		cmd, err = startCmd(c, build, path)
	}
	restore()
	if slave != nil {
		slave.Close()
	}
	if err != nil {
		return Result{Code: startCode(err), Output: err.Error()}
	}
	endGroup, err := runGroup(cmd)
	if err != nil {
		return Result{Code: 1, Problem: err.Error()}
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
	endGroup()
	if r.TimedOut || r.Problem != "" {
		err = <-waited
	}
	endOrphans()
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

func limitText(n uint64) string {
	if n == 0 {
		return "unlimited"
	}
	return strconv.FormatUint(n, 10)
}

type limitExecConfig struct {
	Path     []byte   `json:"path"`
	FullPath []byte   `json:"full_path"`
	Argv     [][]byte `json:"argv"`
	Shell    []byte   `json:"shell"`
	Limits   Limits   `json:"limits"`
}

func init() {
	if fdStr := os.Getenv("WHYNOT_LIMIT_FD"); fdStr != "" {
		runLimitHelper(fdStr)
	}
}

func startCmdWithLimits(c Context, build func(path string, args []string) *exec.Cmd, path, fullPath string, env []string) (*exec.Cmd, error) {
	selfExe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	argv := c.argv()
	rawArgv := make([][]byte, len(argv))
	for i, a := range argv {
		rawArgv[i] = []byte(a)
	}
	payload, err := json.Marshal(limitExecConfig{
		Path:     []byte(path),
		FullPath: []byte(fullPath),
		Argv:     rawArgv,
		Shell:    []byte(c.plainScriptShell()),
		Limits:   c.Limits,
	})
	if err != nil {
		r.Close()
		w.Close()
		return nil, err
	}
	go func() {
		_, _ = w.Write(payload)
		w.Close()
	}()
	cmd := build(selfExe, []string{selfExe})
	cmd.ExtraFiles = []*os.File{r}
	cmd.Env = append(append([]string(nil), env...), "WHYNOT_LIMIT_FD=3")
	err = cmd.Start()
	r.Close()
	return cmd, err
}
