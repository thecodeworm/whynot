//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The program that these tests run, under the names they give it. Its first
// argument says what it does.
const helperSource = `package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func fail(a ...any) {
	fmt.Fprintln(os.Stderr, a...)
	os.Exit(3)
}

func main() {
	self, _ := os.Executable()
	args := os.Args[2:]
	switch os.Args[1] {
	case "need":
		if os.Getenv(args[0]) == "" {
			fail(args[0], "is not set")
		}
	case "read":
		if _, err := os.ReadFile(args[0]); err != nil {
			fail(err)
		}
	case "call":
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		os.Stdout.Write(out)
		if err != nil {
			fail(err)
		}
	case "wants": // a version of a program, which is the name of its folder
		if out, _ := exec.Command(args[0], "where").Output(); string(out) != args[1] {
			fail("found", string(out))
		}
	case "where":
		fmt.Print(filepath.Base(filepath.Dir(self)))
	case "show":
		fmt.Printf("%q\n", args)
	case "value":
		v, ok := os.LookupEnv(args[0])
		fmt.Printf("%q %v\n", v, ok)
	case "leave", "hang": // with another program that goes on
		child := exec.Command(self, "wait")
		if err := child.Start(); err != nil {
			fail(err)
		}
		f, _ := os.OpenFile("pids", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, os.Getpid(), child.Process.Pid)
		f.Close()
		if os.Args[1] == "hang" && os.Getenv("FOO") == "" {
			time.Sleep(5 * time.Minute)
		}
	case "wait":
		time.Sleep(5 * time.Minute)
	case "console": // runs a program in the console that this one has
		in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
		if err != nil {
			fail(err)
		}
		out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
		if err != nil {
			fail(err)
		}
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
		if err := cmd.Run(); err != nil {
			fail(err)
		}
	}
}
`

var buildHelper = sync.OnceValues(func() ([]byte, error) {
	var err error
	if built, err = os.MkdirTemp("", "whynot-test"); err != nil {
		return nil, err
	}
	source, program := filepath.Join(built, "helper.go"), filepath.Join(built, "helper.exe")
	if err := os.WriteFile(source, []byte(helperSource), 0o600); err != nil {
		return nil, err
	}
	if out, err := exec.Command("go", "build", "-o", program, source).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w\n%s", err, out)
	}
	return os.ReadFile(program)
})

// windowsBox has the program in it under these names.
func windowsBox(t *testing.T, names ...string) box {
	t.Helper()
	program, err := buildHelper()
	if err != nil {
		t.Fatal(err)
	}
	b := newBox(t)
	for _, n := range names {
		b.write(n, string(program))
	}
	return b
}

var system32 = os.Getenv("SystemRoot") + `\System32`

// quiet is a value that nothing may show, once it is in a variable with a name
// that asks for it.
const quiet = "quiet-quiet-quiet"

func hush(name string) string { return name + "=" + quiet }

// at puts the folder of the test where an @ is.
func (b box) at(s string) string { return strings.ReplaceAll(s, "@", b.dir) }

// native runs whynot with no other variables than these and the ones in s. If it
// cannot end what it runs, it waits for that, and this ends whynot after a while.
func (b box) native(s side, args ...string) (string, int) {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(b.t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self)
	cmd.WaitDelay = time.Second
	for _, a := range args {
		cmd.Args = append(cmd.Args, b.at(a))
	}
	cmd.Dir = filepath.Join(b.dir, s.cwd)
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", `WHYNOT_DIR=` + b.dir + `\store`, "Path=" + system32, "SystemRoot=" + os.Getenv("SystemRoot")}
	for _, e := range s.env {
		cmd.Env = append(cmd.Env, b.at(e))
	}
	out, _ := cmd.CombinedOutput()
	return string(out), cmd.ProcessState.ExitCode()
}

func TestWindowsFailures(t *testing.T) {
	for _, c := range []struct {
		name      string
		programs  []string
		files     map[string]string
		good, bad side
		args      []string
		want      []string
	}{
		{"a program is in a folder missing from PATH", []string{"job.exe", `tools\faketool.exe`}, nil,
			side{env: []string{"Path=" + system32 + `;C:\no;@\tools;`}}, side{},
			[]string{"--", `.\job.exe`, "call", "faketool", "where"},
			[]string{"1 causes the failure", `PATH is missing @\tools, so ` + "`faketool` is not found", `$env:PATH += ';@\tools'`, `set "PATH=%PATH%;@\tools"`}},
		{"cmd reports a program missing from PATH", []string{`tools\faketool.exe`}, nil,
			side{env: []string{"Path=" + system32 + `;C:\no;@\tools;`}}, side{},
			[]string{"-c", "faketool where"},
			[]string{"1 causes the failure", `PATH is missing @\tools, so ` + "`faketool` is not found", `$env:PATH += ';@\tools'`, `set "PATH=%PATH%;@\tools"`}},
		{"a variable is not set", []string{"job.exe"}, nil,
			side{env: []string{"REPORT_REGION=eu-west-1"}}, side{},
			[]string{"--", "./job", "need", "REPORT_REGION"},
			[]string{"1 causes the failure", "REPORT_REGION is not set where it fails", "$env:REPORT_REGION = 'eu-west-1'", `set "REPORT_REGION=eu-west-1"`}},
		{"it starts in another folder", []string{"job.exe"}, map[string]string{`proj\config.txt`: "x"},
			side{cwd: "proj"}, side{},
			[]string{"--", `@\job.exe`, "read", "config.txt"},
			[]string{"1 causes the failure", `it runs in @ instead of @\proj`, `cd '@\proj'`, `cd /d "@\proj"`}},
		{"an older version of a program comes first", []string{"job.exe", `old\tool.exe`, `new\tool.exe`}, nil,
			side{env: []string{`Path=@\new;@\old`}}, side{env: []string{`Path=@\old`}},
			[]string{"--", `@\job.exe`, "wants", "tool", "new"},
			[]string{"1 causes the failure", `PATH needs @\new first`, `$env:PATH = '@\new;' + $env:PATH`}},
		{"PATHEXT leaves out batch files", nil, map[string]string{`tools\faketool.cmd`: "@exit 0\r\n"},
			side{env: []string{`Path=@\tools`}}, side{env: []string{`Path=@\tools`, "PATHEXT=.COM;.EXE"}},
			[]string{"--", "faketool"},
			[]string{"1 causes the failure", "PATHEXT is set where it fails (.COM;.EXE), but not where it works", "faketool: command not found", "$env:PATHEXT = $null"}},
		{"code for cmd", nil, nil,
			side{env: []string{"MODE=a b"}}, side{env: []string{"MODE=c"}},
			[]string{"-c", `if not "%MODE%"=="a b" (echo wrong mode & exit 4)`},
			[]string{"1 causes the failure", "MODE is c where it fails, but a b where it works", "(exit 4)", "| wrong mode"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := windowsBox(t, c.programs...)
			for n, body := range c.files {
				b.write(n, body)
			}
			record := append([]string{"record"}, c.args...)
			c.good.env = append(c.good.env, clutter...)
			if out, code := b.native(c.good, record...); code != 0 {
				t.Fatalf("the good run should pass, got %d:\n%s", code, out)
			}
			if out, code := b.native(c.bad, record...); code == 0 {
				t.Fatalf("the bad run should fail:\n%s", out)
			}
			out, code := b.native(side{}, "explain", "--yes")
			if code != 0 {
				t.Errorf("explain exit %d", code)
			}
			for _, w := range c.want {
				if !strings.Contains(out, b.at(w)) {
					t.Errorf("missing %q", b.at(w))
				}
			}
			t.Log("\n" + out)
		})
	}
}

// stop ends a program from the folder of the test, and says if it was still
// running. Windows soon gives the number of one that has ended to another program,
// which is not for this test to end.
func (b box) stop(pid string) bool {
	n, _ := strconv.Atoi(pid)
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(n))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	name := make([]uint16, 1024)
	size := uint32(len(name))
	if windows.QueryFullProcessImageName(h, 0, &name[0], &size) != nil || !strings.HasPrefix(windows.UTF16ToString(name[:size]), b.dir) {
		return false
	}
	if s, _ := windows.WaitForSingleObject(h, 0); s == windows.WAIT_OBJECT_0 {
		return false
	}
	_ = windows.TerminateProcess(h, 1)
	return true
}

func (b box) allEnded(atLeast int) {
	b.t.Helper()
	body, _ := os.ReadFile(b.dir + `\pids`)
	pids := strings.Fields(string(body))
	for _, p := range pids {
		if b.stop(p) {
			b.t.Errorf("%s was still running", p)
		}
	}
	if len(pids) < atLeast {
		b.t.Errorf("started only %q", pids)
	}
}

func TestTimeoutEndsAllOfItOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	if out, code := b.native(side{env: []string{"FOO=1"}}, "record", "-o", "good.json", "--", `.\job.exe`, "hang"); code != 0 {
		t.Fatal(out)
	}
	pids, _ := os.ReadFile(b.dir + `\pids`)
	if !b.stop(strings.Fields(string(pids))[1]) {
		t.Error("record ended a program that the command left running")
	}
	// The same command, as it would be recorded where it hangs until someone stops it.
	saved, _ := os.ReadFile(b.dir + `\good.json`)
	b.write("bad.json", strings.NewReplacer(`"FOO": "1",`, "", `"exit_code": 0`, `"exit_code": 1`).Replace(string(saved)))
	out, code := b.native(side{}, "explain", "--yes", "--timeout", "4s", "good.json", "bad.json")
	if code != 0 || !strings.Contains(out, "FOO is not set where it fails") || !strings.Contains(out, "It hangs and never finishes") {
		t.Errorf("exit %d\n%s", code, out)
	}
	b.allEnded(10)
}

// Without a job, whynot could not end all of it. Windows takes no program that
// has ended into one.
func TestNoRunWithoutAJob(t *testing.T) {
	cmd := exec.Command(system32+`\cmd.exe`, "/c", "exit")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Process.WithHandle(func(h uintptr) { _, _ = windows.WaitForSingleObject(windows.Handle(h), windows.INFINITE) })
	if _, err := runGroup(cmd); err == nil || !strings.Contains(err.Error(), "could not make sure that it can end the command") {
		t.Errorf("got %v", err)
	}
}

// What a command leaves behind must not be there in the next run.
func TestNothingIsLeftBehindOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	c := Context{Argv: []string{`.\job.exe`, "leave"}, Cwd: b.dir, Env: map[string]string{"PATH": system32}}
	if r := replay(t.Context(), c, 20*time.Second, nil, nil); !r.passed() {
		t.Errorf("%+v", r)
	}
	b.allEnded(2)
}

func TestFindProgramOnWindows(t *testing.T) {
	b := newBox(t)
	for _, n := range []string{`tools\a.exe`, `tools\b.cmd`, `tools\b.vbs`, `tools\c.txt`, `tools\noext`, `tools\v3.12.exe`, `a;b\d.exe`, "here.exe", "script.sh", "tool.py"} {
		b.write(n, "")
	}
	drive := filepath.VolumeName(b.dir)
	for _, c := range []struct{ name, path, ext, want string }{
		{"a", `@\tools`, "", `@\tools\a.exe`},
		{"A.EXE", `@\tools`, "", `@\tools\A.EXE`},
		{"a", `C:\no;"";"@\tools";;`, "", `@\tools\a.exe`},
		{"d", `"@\a;b"`, "", `@\a;b\d.exe`},
		{"b", `@\tools`, "", `@\tools\b.cmd`},
		{"b", `@\tools`, ".VBS;.CMD", "b: cannot run"}, // a shell takes the first one
		{"b", `@\tools`, ".exe", "b: command not found"},
		{"b.cmd", `@\tools`, ".exe", `@\tools\b.cmd`}, // it says which one
		{"c", `@\tools`, "", "c: command not found"},
		{"noext", `@\tools`, "", "noext: command not found"},
		{"v3.12", `@\tools`, "", `@\tools\v3.12.exe`},
		{"here", `@\tools`, "", `here: command not found. There is one in the folder this runs in, so call it .\here`},
		{"here", `@\tools;.`, "", `@\here.exe`},
		{`.\here`, "", "", `@\here.exe`},
		{"./here.exe", "", "", `@\here.exe`},
		{`tools/a`, "", "", `@\tools\a.exe`},
		{`tools\..\here`, "", "", `@\here.exe`},
		{`@\tools\a`, "", "", `@\tools\a.exe`},
		{strings.TrimPrefix(b.dir, drive) + `\here`, "", "", `@\here.exe`},
		{`.\script.sh`, "", "", `.\script.sh: cannot run`},
		{`.\tools\noext`, "", "", `.\tools\noext: cannot run`},
		{`.\tool`, "", ".EXE;.PY", `.\tool: cannot run`},
		{`.\tools`, "", "", `.\tools: No such file or directory`},
		{"", `@\tools`, "", ": command not found"},
	} {
		env := map[string]string{"PATH": b.at(c.path)}
		if c.ext != "" {
			env["PATHEXT"] = c.ext
		}
		got, err := lookPath(b.at(c.name), Context{Cwd: b.dir, Env: env})
		if err != nil {
			got = err.Error()
			var p *os.PathError
			if errors.As(err, &p) {
				got = p.Path + ": " + p.Op
			}
		}
		if got != b.at(c.want) {
			t.Errorf("%q in %q (%s): got %s, want %s", c.name, c.path, c.ext, got, b.at(c.want))
		}
	}
	if got := splitPath(`C:\a;"";"C:\b;c"; ;D:\`); len(got) != 3 || joinPath(got) != `C:\a;"C:\b;c";D:\` {
		t.Errorf("%q", got)
	}
	if got := searchPath(map[string]string{}); got != "" {
		t.Errorf("without PATH: %s", got)
	}
}

// cmd reads the arguments of a batch file first, and must run nothing in them.
func TestBatchFilesOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "show.exe")
	b.write(`a b & c\job.cmd`, "@\"%~dp0..\\show.exe\" show %*\r\n")
	args := []string{"plain", "two words", "", "a&echo RAN", "x|more", "<in", ">out", "^", "(a)", `say "hi"`, `C:\my dir\`, `a&b\`, `{"a": 1}`, "50%", "a=b", "é日ü"}
	for _, path := range []string{`@\a b & c\job.cmd`, `a b & c/job`} {
		out, code := b.native(side{}, append([]string{"record", "-o", "r.json", "--", path}, args...)...)
		if want := fmt.Sprintf("%q\n", args); code != 0 || !strings.HasPrefix(out, want) {
			t.Errorf("exit %d, got\n%swant\n%s", code, out, want)
		}
	}
	for _, a := range []string{"%PATH%", "one\ntwo", `"&echo RAN`} {
		if out, code := b.native(side{}, "record", "-o", "r.json", "--", `.\a b & c\job`, a); code != 126 || !strings.Contains(out, "would change the argument") || strings.Contains(out, "\nRAN") {
			t.Errorf("%q: exit %d\n%s", a, code, out)
		}
	}
	b.write("seven.bat", "@exit /b 7\r\n")
	if out, code := b.native(side{}, "record", "-o", "r.json", "--", "./seven.bat"); code != 7 {
		t.Errorf("exit %d\n%s", code, out)
	}
}

const powerShell = `\WindowsPowerShell\v1.0\powershell.exe`

func TestCodeOnWindows(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	for _, c := range []struct {
		shell, code string
		exit        int
		want        string
	}{
		{"", `echo "a b" & exit 5`, 5, "\"a b\" \r\n"},
		{"", "echo %SHELL%\r\n", 0, "%SHELL%\r\n"},
		{system32 + `\cmd.exe`, `echo "%SystemRoot%"`, 0, `"` + os.Getenv("SystemRoot") + "\"\r\n"},
		{system32 + powerShell, `$a = "a  b"; "$a '1'"; exit 6`, 6, "a  b '1'\r\n"},
		{"", "echo one\necho two", 126, "cannot run this code: cmd would only run its first line"},
		{`C:\no\bash.exe`, "true", 127, `C:\no\bash.exe: No such file or directory`},
	} {
		s := side{}
		if c.shell != "" {
			s.env = []string{"SHELL=" + c.shell}
		}
		if out, code := b.native(s, "record", "-o", "r.json", "-c", c.code); code != c.exit || !strings.HasPrefix(out, c.want) {
			t.Errorf("%s %q: exit %d, got %q", c.shell, c.code, code, out)
		}
	}
	// To name a secret is not to show one.
	for _, code := range []string{"echo --token %MY_TOKEN%", "echo --token $env:MY_TOKEN", "echo --token ${env:MY_TOKEN}"} {
		if out, _ := b.native(side{}, "record", "-o", "r.json", "-c", code); strings.Contains(out, "careful") {
			t.Errorf("%s:\n%s", code, out)
		}
	}
	if got := scriptArgv(Context{Script: "x", Env: map[string]string{"SHELL": `C:\Program Files\Git\usr\bin\bash.exe`}}); got[1] != "-c" {
		t.Errorf("Git Bash: %q", got)
	}
}

func TestRecordOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	b.write("damaged.exe", "no program")
	b.write("job.ps1", "exit 0")
	for _, c := range []struct {
		args []string
		exit int
		want string
	}{
		{[]string{`.\job.exe`, "show", "a b", `c "d"`}, 0, `["a b" "c \"d\""]` + "\n"},
		{[]string{`.\job.exe`, "need", "NOTHING"}, 3, "NOTHING is not set\n"},
		{[]string{"no-such-program"}, 127, "no-such-program: command not found\n"},
		{[]string{`.\damaged.exe`}, 126, `.\damaged.exe: cannot run this program: it is damaged`},
		{[]string{`.\job.ps1`}, 126, `cannot run .\job.ps1: Windows starts only`},
	} {
		if out, code := b.native(side{}, append([]string{"record", "-o", "r.json", "--"}, c.args...)...); code != c.exit || !strings.HasPrefix(out, c.want) {
			t.Errorf("%q: exit %d\n%s", c.args, code, out)
		}
	}
}

func TestTerminalOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	for _, inOne := range []bool{false, true} {
		cmd := exec.Command(self)
		if inOne { // a new one, that nobody sees
			cmd = exec.Command(b.dir+`\job.exe`, "console", self)
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		}
		cmd.Args = append(cmd.Args, "record", "-o", "r.json", "--", `.\job.exe`, "show")
		cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "PATH=" + system32}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		s, err := loadFile(b.dir + `\r.json`)
		if want := [3]bool{inOne, inOne, inOne}; err != nil || s.Context.TTY != want || (s.Place == "terminal") != inOne {
			t.Errorf("in a console %v: %v, recorded %v in %q", inOne, err, s.Context.TTY, s.Place)
		}
	}
}

// Many programs do not start without this variable, and Go adds it by itself.
func TestSystemRootIsNotPutBack(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	c := Context{Argv: []string{`.\job.exe`, "value", "SystemRoot"}, Cwd: b.dir, Env: map[string]string{"PATH": system32}}
	if r := replay(t.Context(), c, 20*time.Second, nil, nil); r.Output != "\"\" true\n" {
		t.Errorf("without it: %+v", r)
	}
	c.Env["SYSTEMROOT"] = `C:\elsewhere`
	if r := replay(t.Context(), c, 20*time.Second, nil, nil); r.Output != "\"C:\\\\elsewhere\" true\n" {
		t.Errorf("with another one: %+v", r)
	}
}

func TestNamesIgnoreCaseOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	job := []string{"--", `.\job.exe`, "need", "regION"}
	b.native(side{env: []string{"Mode=x", "Region=eu", hush("My_Token"), "ComSpec=c"}}, append([]string{"record", "-o", "good.json"}, job...)...)
	b.native(side{env: []string{"PATH=" + system32, "MODE=x", hush("MY_TOKEN"), "COMSPEC=c"}}, append([]string{"record", "-o", "bad.json"}, job...)...)
	out, code := b.native(side{}, "explain", "--list", "good.json", "bad.json")
	if code != 0 || strings.Contains(strings.ToUpper(out), "MODE") || strings.Contains(out, "PATH") || strings.Contains(out, "COMSPEC") || !strings.Contains(out, "Region") {
		t.Errorf("exit %d\n%s", code, out)
	}
	out, code = b.native(side{env: []string{hush("my_token")}}, "explain", "--yes", "good.json", "bad.json")
	if code != 0 || !strings.Contains(out, "1 differences found. 1 causes the failure") || !strings.Contains(out, "Region is not set where it fails") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if got := fmt.Sprint(oneName([]string{"Path=1", `=C:=C:\x`, "Foo=1", "PATH=2", "FOO=3"})); got != `[FOO=3 PATH=2 =C:=C:\x]` {
		t.Error(got)
	}
}

func TestNotOnWindowsYet(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "job.exe")
	for _, place := range []string{"cron", "ci", "ssh", "sudo"} {
		if out, code := b.native(side{}, place, "--yes", "--", `.\job.exe`, "show"); code != 2 || !strings.Contains(out, place+" does not work on Windows yet") {
			t.Errorf("%s: exit %d\n%s", place, code, out)
		}
	}
	job := []string{"--", `.\job.exe`, "need", "FOO"}
	b.native(side{env: []string{"FOO=1"}}, append([]string{"record", "-o", "good.json"}, job...)...)
	b.native(side{}, append([]string{"record", "-o", "bad.json"}, job...)...)
	if out, code := b.native(side{}, "explain", "--yes", "--input", "y", "good.json", "bad.json"); code != 2 || !strings.Contains(out, "--input") {
		t.Errorf("exit %d\n%s", code, out)
	}

	// Recorded in a terminal, which a test run does not have.
	inTerminal := func(file string) {
		saved, _ := os.ReadFile(filepath.Join(b.dir, file))
		b.write(file, strings.Replace(string(saved), "false", "true", 1))
	}
	load := func(file string) Snapshot {
		s, err := loadFile(filepath.Join(b.dir, file))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	inTerminal("good.json")
	good, bad := load("good.json"), load("bad.json")
	if out, code := b.native(side{}, "explain", "--list", "good.json", "bad.json"); code != 0 || !strings.Contains(out, "terminal for input") {
		t.Errorf("exit %d\n%s", code, out)
	}
	g, w, factors, untested, _ := compare(good, bad, good.Host, map[string]string{}, false)
	if len(factors) != 1 || len(untested) != 1 || !strings.Contains(untested[0], "terminal for input vs no terminal (a test run has none") || g.TTY[0] || w.TTY[0] {
		t.Errorf("%+v %q", factors, untested)
	}
	inTerminal("bad.json")
	b.write("job.exe", "no program") // so that it fails with both
	if out, code := b.native(side{}, "explain", "--yes", "good.json", "bad.json"); code != 3 || !strings.Contains(out, "both were recorded in a terminal") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestEnvAndDiffOnWindows(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write(`sub\x`, "")
	there := side{cwd: "sub", env: []string{`Path=C:\both;C:\there only`, hush("API_TOKEN"), "MODE=a"}}
	out, code := b.native(there, "env")
	if code != 0 || !strings.Contains(out, b.at(`folder         @\sub`)) || !strings.Contains(out, "machine        windows/") || !strings.Contains(out, "\nPATH=C:\\both;C:\\there only\n") || strings.Contains(out, quiet) {
		t.Errorf("exit %d\n%s", code, out)
	}
	for _, w := range []string{"umask", "open files", "uid", "time zone"} { // Windows has none, or does not say
		if strings.Contains(out, w) {
			t.Errorf("shows %q\n%s", w, out)
		}
	}
	if _, code := b.native(there, "env", "-o", `@\there.json`); code != 0 {
		t.Fatal(code)
	}
	out, _ = b.native(side{env: []string{`PATH=C:\both;C:\here only;`, "MODE=b"}}, "diff", "there.json")
	for _, w := range []string{`only in this shell: C:\here only`, `only in there.json: C:\there only`, "API_TOKEN", "set (hidden)", "MODE", "folder"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q\n%s", w, out)
		}
	}
}

// A line to copy has to give the same value in the shell it is for. A program
// that the shell starts looks at it, because an empty value is not the same as
// no variable.
func TestFixesOnWindows(t *testing.T) {
	t.Parallel()
	b := windowsBox(t, "helper.exe")
	seen := func(cmd *exec.Cmd, before string) string {
		t.Helper()
		cmd.Dir = b.dir
		if cmd.Env = os.Environ(); before != "" {
			cmd.Env = append(cmd.Env, before)
		}
		out, err := cmd.Output()
		if err != nil {
			t.Error(cmd, err)
		}
		return strings.TrimSpace(string(out))
	}
	in := func(shell, line, before string) string {
		t.Helper()
		return seen(exec.Command(shell, "-NoProfile", "-Command",
			"[Console]::OutputEncoding = New-Object Text.UTF8Encoding $false; "+line+`; & .\helper.exe value V`), before)
	}
	inCmd := func(line, before string) string {
		t.Helper()
		b.write("t.cmd", "@chcp 65001 >nul\r\n@"+line+"\r\n@.\\helper.exe value V\r\n")
		return seen(exec.Command(b.dir+`\t.cmd`), before)
	}
	old, now := system32+powerShell, "" // PowerShell 7.5 or newer, if there is one
	if p, err := exec.LookPath("pwsh"); err == nil && seen(exec.Command(p, "-NoProfile", "-Command", "$PSVersionTable.PSVersion -ge '7.5'"), "") == "True" {
		now = p
	}
	for _, v := range []string{"plain", "a b", "it's", "it’s", `"x" & y`, "50%", "%PATH%", "$env:PATH `n $(1)", "a;b", `C:\my dir\`, "日本", "^a^"} {
		first, second, hasCmd := strings.Cut(systemFix(Factor{Kind: "env", Name: "V", Good: &v}, "terminal", v), "\n")
		line, _, _ := strings.Cut(first, "   (")
		want := fmt.Sprintf("%q true", v)
		if got := in(old, line, ""); got != want {
			t.Errorf("%q as %s gives %s", v, line, got)
		}
		if hasCmd == strings.ContainsAny(v, `%"`) {
			t.Errorf("%q: %s\n%s", v, first, second)
		}
		if !hasCmd {
			continue
		}
		_, line, _ = strings.Cut(second, "in cmd:  ")
		if got := inCmd(line, ""); got != want {
			t.Errorf("%q as %s gives %s", v, line, got)
		}
	}

	const none, empty = `"" false`, `"" true`
	fixed := systemFix(Factor{Kind: "env", Name: "V", Good: ptr("")}, "terminal", "")
	if want := "$env:V = ''   (in PowerShell 7.5 or newer, before the command)\n       (cmd, and PowerShell before 7.5, take away a variable that is set to nothing)"; fixed != want {
		t.Errorf("an empty value: %s", fixed)
	}
	if got := systemFix(Factor{Kind: "env", Name: "A(1)", Good: ptr("")}, "terminal", ""); !strings.Contains(got, "to:  ''\n") || !strings.Contains(got, "take away") {
		t.Errorf("an empty value with an odd name: %s", got)
	}
	if now == "" {
		t.Log("no PowerShell 7.5 or newer here to try an empty value in")
	} else if got := in(now, "$env:V = ''", "V=x"); got != empty {
		t.Errorf("a new PowerShell leaves %s", got)
	}
	if a, b := in(old, "$env:V = ''", "V=x"), inCmd(`set "V="`, "V=x"); a != none || b != none { // what the note says
		t.Errorf("Windows PowerShell leaves %s, and cmd %s", a, b)
	}

	first, second, _ := strings.Cut(systemFix(Factor{Kind: "env", Name: "V", Bad: ptr("")}, "terminal", ""), "\n")
	line, _, _ := strings.Cut(first, "   (")
	_, cmdLine, _ := strings.Cut(second, "in cmd:  ")
	for _, before := range []string{"V=", "V=x"} {
		if a, b := in(old, line, before), inCmd(cmdLine, before); a != none || b != none {
			t.Errorf("without %s: %s leaves %s, and %s leaves %s", before, line, a, cmdLine, b)
		}
	}

	for _, c := range []struct {
		f           Factor
		place, want string
	}{
		{Factor{Kind: "env", Name: "API_TOKEN", Good: ptr(quiet)}, "terminal", "$env:API_TOKEN = <your value>"},
		{Factor{Kind: "env", Name: "X", Good: ptr("a\x1b[31m")}, "terminal", "$env:X = " + missing},
		{Factor{Kind: "env", Name: "ProgramFiles(x86)", Good: ptr("x")}, "terminal", "set the variable 'ProgramFiles(x86)' before the command, to:  'x'"},
		{Factor{Kind: "env", Name: "PATH", Good: ptr("x"), Add: []string{`C:\a`, `C:\b's`}}, "github", "echo 'C:\\a' >> $env:GITHUB_PATH\n       echo 'C:\\b''s' >>"},
		{Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, "github", "add it to the step's env:\n       REGION: \"eu\""},
	} {
		if got := fix(c.f, c.place, Context{Env: map[string]string{}}, ""); !strings.Contains(got, c.want) || strings.Contains(got, "\x1b") || strings.Contains(got, quiet) {
			t.Errorf("%s in %s: %s", c.f.Name, c.place, got)
		}
	}
	for s, want := range map[string]string{`.\job.cmd`: `.\job.cmd`, "a b": `"a b"`, "it's": `"it's"`, "$x": "'$x'", `say "hi"`: `'say "hi"'`, "": `""`, "a,b": `"a,b"`} {
		if got := shellQuote(s); got != want {
			t.Errorf("%q: got %s, want %s", s, got, want)
		}
	}
}

func TestQuestionNamesWhatElseRunsOnWindows(t *testing.T) {
	b := newBox(t)
	b.write(`evil\x`, "")
	c := Context{Argv: []string{`.\job.exe`}, Cwd: b.dir + `\evil`, Env: map[string]string{
		"PATH": system32 + `;` + b.dir + `\evil;C:\no such folder;`, "PathExt": ".JS", "node_options": "--require x", "Mode": "fast"}}
	got := strings.Join(alsoRuns(map[string]string{"PATH": system32}, c), "\n")
	for _, w := range []string{`the folder ` + b.dir + `\evil`, "PathExt=.JS", "node_options=--require x", `is started in ` + b.dir + `\evil`} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in\n%s", w, got)
		}
	}
	if strings.Contains(got, "Mode") || strings.Contains(got, "no such") {
		t.Error(got)
	}
}
