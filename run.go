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
	"strconv"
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

// executable says if this account may run a file. Its permissions alone do not
// tell: they can allow it for the owner only.
func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0 && syscall.Access(p, canRun) == nil
}

// lookPath finds a program the way a shell in that context would.
func lookPath(name, path, cwd string) (string, error) {
	_, full, err := findProgram(name, path, cwd)
	return full, err
}

// findProgram also returns the path a shell would run it by. A script sees that
// one as $0, so "./job.sh" must not turn into a full path.
func findProgram(name, path, cwd string) (typed, full string, err error) {
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(cwd, p)
	}
	if strings.Contains(name, "/") {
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
	for _, d := range strings.Split(path, ":") {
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

// resolve returns the full path of the program a command runs.
func resolve(c Context) (string, error) {
	_, full, err := program(c)
	return full, err
}

func program(c Context) (typed, full string, err error) {
	if !c.hasCommand() {
		return "", "", errors.New("there is no command")
	}
	return findProgram(c.argv()[0], searchPath(c.Env), c.Cwd)
}

func startCode(err error) int {
	// Shells say 127 when nothing is there, and 126 when it is but cannot run.
	var start *os.PathError
	if errors.Is(err, errBinary) || strings.Contains(err.Error(), "ermission denied") ||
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
	err := cmd.Start()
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
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGUSR1, syscall.SIGUSR2} {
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
	adoptOrphans()
	var cmd *exec.Cmd
	if c.Limits.any() {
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
	// The command has its own process group, so this also ends what it left
	// behind, except for programs that left the group, as setsid and daemons do.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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

func runLimitHelper(fdStr string) {
	fd, err := strconv.Atoi(fdStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "whynot: invalid limit fd: %v\n", err)
		os.Exit(1)
	}
	f := os.NewFile(uintptr(fd), "limits")
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "whynot: reading limits: %v\n", err)
		os.Exit(1)
	}
	var cfg limitExecConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "whynot: decoding limits: %v\n", err)
		os.Exit(1)
	}
	var cleanEnv []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "WHYNOT_LIMIT_FD=") {
			cleanEnv = append(cleanEnv, kv)
		}
	}
	for _, spec := range resourceSpecs {
		l := spec.get(cfg.Limits)
		if l == nil {
			continue
		}
		var rlim syscall.Rlimit
		if err := syscall.Getrlimit(spec.resource, &rlim); err != nil {
			fmt.Fprintf(os.Stderr, "whynot: could not read %s: %v\n", spec.name, err)
			os.Exit(1)
		}
		want := toRlimVal(l)
		if !isUnlimited(uint64(rlim.Max)) && (isUnlimited(want) || want > uint64(rlim.Max)) {
			want = uint64(rlim.Max)
		}
		setLimit(&rlim.Cur, want)
		if err := syscall.Setrlimit(spec.resource, &rlim); err != nil {
			fmt.Fprintf(os.Stderr, "whynot: could not set %s: %v\n", spec.name, err)
			os.Exit(1)
		}
	}
	argv := make([]string, len(cfg.Argv))
	for i, a := range cfg.Argv {
		argv[i] = string(a)
	}
	err = syscall.Exec(string(cfg.Path), argv, cleanEnv)
	if errors.Is(err, syscall.ENOEXEC) {
		if isBinary(string(cfg.FullPath)) {
			fmt.Fprintf(os.Stderr, "%s: %v\n", argv[0], errBinary)
			os.Exit(126)
		}
		p := string(cfg.Path)
		if strings.HasPrefix(p, "-") {
			p = "./" + p
		}
		sh := string(cfg.Shell)
		args := append([]string{filepath.Base(sh), p}, argv[1:]...)
		err = syscall.Exec(sh, args, cleanEnv)
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(startCode(err))
}
