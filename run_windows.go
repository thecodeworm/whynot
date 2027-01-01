package main

// What run.go needs from Windows. A test run has no terminal here yet. There is
// nothing to do for limits: Windows has no umask and no open-file limit.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// hasTerminals says if a test run can have a terminal.
const hasTerminals = false

// separators are what a name has when it says which folder the program is in.
const separators = `\/:`

func openTerminal() (master, slave *os.File, err error) {
	return nil, nil, errors.New("a test run has none on Windows yet")
}

func joinPath(dirs []string) string { return strings.Join(dirs, ";") }

// findProgram looks in PATH and not in the current folder first. cmd does look
// there first, and PowerShell does not. whynot starts the program itself, and
// neither its own command line nor a recording says which of the two it was
// typed in. To guess could mean to test another program than the one that
// failed. .\tool means the same in both, so that is how to call one in the
// current folder, and the error says so.
//
// typed is the full path too, because a batch file cannot be started by a name
// such as ./job.cmd: cmd takes the / for the start of an option.
func findProgram(name string, c Context) (typed, full string, err error) {
	abs := func(p string) string {
		switch {
		case filepath.IsAbs(p):
			return filepath.Clean(p)
		case os.IsPathSeparator(p[0]): // on the same drive
			return filepath.Clean(filepath.VolumeName(c.Cwd) + p)
		}
		return filepath.Join(c.Cwd, p)
	}
	exts := extensions(c.Env)
	if strings.ContainsAny(name, separators) {
		p := fileToRun(abs(name), exts)
		if p == "" {
			if !executable(abs(name)) {
				return "", "", fmt.Errorf("%s: No such file or directory", name)
			}
			p = abs(name)
		}
		return p, p, canStart(name, p)
	}
	if name != "" {
		for _, d := range splitPath(searchPath(c.Env)) {
			if p := fileToRun(abs(strings.ReplaceAll(d, `"`, "")+`\`+name), exts); p != "" {
				return p, p, canStart(name, p)
			}
		}
		if fileToRun(abs(name), exts) != "" {
			return "", "", fmt.Errorf(`%s: command not found. There is one in the folder this runs in, so call it .\%s`, name, name)
		}
	}
	return "", "", fmt.Errorf("%s: command not found", name)
}

// extensions are the ones that a program can have when its name is given
// without one.
func extensions(env map[string]string) []string {
	list := env["PATHEXT"]
	if list == "" {
		list = ".COM;.EXE;.BAT;.CMD"
	}
	var exts []string
	for _, e := range strings.Split(strings.ToLower(list), ";") {
		if e = strings.TrimPrefix(strings.TrimSpace(e), "."); e != "" {
			exts = append(exts, "."+e)
		}
	}
	return exts
}

// fileToRun returns the file that a path stands for, or "" when there is none. A
// name that has an extension works as it is.
func fileToRun(path string, exts []string) string {
	if filepath.Ext(path) != "" && executable(path) {
		return path
	}
	for _, e := range exts {
		if executable(path + e) {
			return path + e
		}
	}
	return ""
}

// canStart gives an error for a file that needs another program to run it. A
// shell knows which one, from PATHEXT and the settings of Windows. whynot does
// not, so it does not guess.
func canStart(name, path string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com", ".bat", ".cmd":
		return nil
	}
	return cannotRun(name, "Windows starts only .exe, .com, .bat and .cmd files by itself. Put the program that runs it in front, as in: powershell -File job.ps1")
}

// cannotRun is the error for something that is there and does not start. The
// type makes startCode return 126, as for a file that may not be run elsewhere.
func cannotRun(name, why string) error {
	return &os.PathError{Op: "cannot run", Path: name, Err: errors.New(why)}
}

// executable says if there is a file. Its name decides if Windows can start it.
func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// scriptArgv is how the code given with -c is run. SHELL is normally not set on
// Windows, and then a line of code is for cmd. Git Bash does set it.
func scriptArgv(c Context) []string {
	sh := c.Env["SHELL"]
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(sh)), ".exe") {
	case "powershell", "pwsh":
		return []string{sh, "-NoProfile", "-Command", c.Script}
	case ".": // not set
		if sh = c.Env["COMSPEC"]; sh == "" {
			sh = "cmd.exe"
		}
		fallthrough
	case "cmd":
		return []string{sh, "/d", "/s", "/c", c.Script}
	}
	return []string{sh, "-c", c.Script}
}

// reference is how code names a variable, in cmd, PowerShell and Git Bash.
var reference = regexp.MustCompile(`(?i)"?(%\w+%|\$(env:)?\w+|\$\{(env:)?\w+\})"?`)

// ownVars makes up for something that Go does: it adds SYSTEMROOT to every
// environment without it, because many programs do not start then. That would
// hide what is wrong with a run that lacks it. When it is there and empty, Go
// leaves it alone. It is what record gives the command too, if whynot itself was
// started without it.
func ownVars(c Context) []string {
	if _, ok := c.Env["SYSTEMROOT"]; ok {
		return nil
	}
	return []string{"SYSTEMROOT="}
}

func start(cmd *exec.Cmd, c Context) error {
	line, err := commandLine(cmd, c)
	if err != nil {
		return err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = line
	err = cmd.Start()
	if errors.Is(err, windows.ERROR_BAD_EXE_FORMAT) || errors.Is(err, windows.ERROR_EXE_MACHINE_TYPE_MISMATCH) {
		return fmt.Errorf("%s: %w", cmd.Args[0], errBinary)
	}
	return err
}

// commandLine writes the arguments for cmd, which also runs .bat and .cmd files.
// It reads them by rules of its own. For any other program it returns "", and Go
// writes them.
func commandLine(cmd *exec.Cmd, c Context) (string, error) {
	line := `"` + cmd.Path + `"`
	if c.Script != "" && strings.EqualFold(filepath.Base(cmd.Path), "cmd.exe") {
		code := strings.TrimRight(c.Script, "\r\n")
		if strings.ContainsAny(code, "\r\n") {
			return "", cannotRun("this code", "cmd would only run its first line. Put it in a .cmd file")
		}
		return line + ` /d /s /c "` + code + `"`, nil // /s takes off these two quotes, and no others
	}
	if ext := strings.ToLower(filepath.Ext(cmd.Path)); ext != ".bat" && ext != ".cmd" {
		return "", nil
	}
	for _, a := range cmd.Args[1:] {
		if strings.Count(a, "%") > 1 || strings.ContainsAny(a, "\r\n") || (strings.Contains(a, `"`) && strings.ContainsAny(a, "&|<>^")) {
			return "", cannotRun(cmd.Args[0], "cmd runs this file, and it would change the argument "+shellQuote(clean(a, 200)))
		}
		line += " " + batchArg(a)
	}
	return `"` + line + `"`, nil // Windows puts "cmd /c" in front, and cmd takes off these two quotes
}

// batchArg writes an argument the way Go does, and puts quotes around more of
// them: without, cmd would run what comes after an &.
func batchArg(a string) string {
	if strings.ContainsAny(a, "&|<>()^") && !strings.ContainsAny(a, " \t\"") {
		ends := len(a) - len(strings.TrimRight(a, `\`)) // each \ before a quote has to be there twice
		return `"` + a + strings.Repeat(`\`, ends) + `"`
	}
	return syscall.EscapeArg(a)
}

// More variables that decide which code runs, on Windows only.
var runsCodeToo = regexp.MustCompile(`^(COMSPEC|PATHEXT|PSMODULEPATH|SYSTEMROOT|WINDIR|USERPROFILE|(LOCAL)?APPDATA|COR(ECLR)?_.*|DOTNET_STARTUP_HOOKS)$`)

// canRunCode says if a variable makes something run more code than the command.
func canRunCode(name string) bool {
	name = strings.ToUpper(name)
	return runsCode.MatchString(name) || runsCodeToo.MatchString(name)
}

// copyErr fails the way it does without tee. record then leaves the command's
// errors alone, and saves no copy of them.
func copyErr(*tail) (*os.File, func(), error) { return nil, nil, errors.New("there is no tee") }

// passedOn are Ctrl-C and the closing of the console. The console sends those to
// the command as well, so whynot only has to outlive it.
var passedOn = []os.Signal{syscall.SIGINT, syscall.SIGTERM}

// keyboard has nothing to tell apart: the command gets every Ctrl-C that whynot gets.
type keyboard struct{}

func watchKeyboard() *keyboard { return &keyboard{} }

func (*keyboard) sent() bool { return true }

func (*keyboard) stop() {}

// ownSession gives a test run a console of its own that nobody sees. So it can
// ask nothing in the real one, and Ctrl-C is for whynot alone. The command does
// not begin until runGroup has it.
func ownSession(cmd *exec.Cmd, _ Context) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED}
}

// runGroup puts a test run in a job object and lets it begin. What a program in
// a job starts is in the job too, so the function that this returns ends all of
// it. Only what another program starts for it stays outside, such as a service
// or the Task Scheduler.
func runGroup(cmd *exec.Cmd) (end func(), err error) {
	job, err := newJob()
	if err == nil {
		if e := cmd.Process.WithHandle(func(h uintptr) {
			err = windows.AssignProcessToJobObject(job, windows.Handle(h))
		}); e != nil {
			err = e
		}
	}
	if err == nil {
		err = begin(uint32(cmd.Process.Pid))
	}
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("whynot could not make sure that it can end the command: %w", err)
	}
	return func() {
		left := members(job)
		_ = windows.TerminateJobObject(job, 1)
		// That does not wait for the end, and the next run could find a file or a
		// port still in use.
		until := time.Now().Add(2 * time.Second)
		for _, h := range left {
			_, _ = windows.WaitForSingleObject(h, uint32(max(0, time.Until(until).Milliseconds())))
			_ = windows.CloseHandle(h)
		}
		_ = windows.CloseHandle(job)
	}, nil
}

func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	// When whynot is ended itself, its handle is closed, and so is the job.
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// members opens the programs that are in a job, so that they can be waited for.
func members(job windows.Handle) []windows.Handle {
	var list struct { // JOBOBJECT_BASIC_PROCESS_ID_LIST
		all, listed uint32
		pids        [512]uintptr
	}
	_ = windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil)
	var open []windows.Handle
	for _, pid := range list.pids[:min(int(list.listed), len(list.pids))] {
		if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)); err == nil {
			open = append(open, h)
		}
	}
	return open
}

// begin starts the threads of a program that was made with CREATE_SUSPENDED.
// There is one, and Go does not keep its handle.
func begin(pid uint32) error {
	list, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(list)
	found := false
	e := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(list, &e); err == nil; err = windows.Thread32Next(list, &e) {
		if e.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, e.ThreadID)
		if err != nil {
			return err
		}
		_, err = windows.ResumeThread(thread)
		_ = windows.CloseHandle(thread)
		if err != nil {
			return err
		}
		found = true
	}
	if !found {
		return errors.New("it has no thread")
	}
	return nil
}

func setLimits(Context) (func(), error) { return func() {}, nil }

// canOpen says yes only to 0, which stands for no limit.
func canOpen(limit uint64) bool { return limit == 0 }

func mostFiles() string { return "none, because Windows has no such limit" }
