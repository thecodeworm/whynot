//go:build unix

package main

// Signals and sessions, as Unix has them.

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("still waiting for %s", what)
}

// A script must see the same $0 as without whynot.
func TestScriptNameIsKept(t *testing.T) {
	needsBinBash(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed; skipping test")
	}
	t.Parallel()
	b := newBox(t)
	b.write("s.sh", "#!/bin/sh\necho \"$0\"\n")
	b.write("plain", "echo \"$0\"\n")
	b.write("-odd/plain", "echo \"$0\"\n")
	b.write("only-relative.sh", "#!/bin/sh\necho \"$0\"\n[ \"$0\" = ./only-relative.sh ]\n")
	for _, c := range []struct{ typed, path string }{
		{"./s.sh", ""}, {"./plain", ""}, {"../" + filepath.Base(b.dir) + "/s.sh", ""}, {b.dir + "/s.sh", ""},
		{"s.sh", ".:/usr/bin:/bin"}, {"s.sh", "/usr/bin:/bin:" + b.dir + "/"},
	} {
		s := side{env: []string{"SHELL=/bin/bash"}}
		if c.path != "" {
			s.env = append(s.env, "PATH="+c.path)
		}
		cmd := exec.Command("/bin/bash", "-c", c.typed)
		cmd.Dir, cmd.Env = b.dir, []string{"PATH=" + c.path}
		want, err := cmd.Output()
		if err != nil {
			t.Fatalf("%q: %v", c.typed, err)
		}
		if out, _ := b.whynot(s, "record", "--", c.typed); !strings.HasPrefix(out, string(want)) {
			t.Errorf("%q: got %q, want %q", c.typed, out, want)
		}
	}
	if out, code := b.whynot(side{}, "record", "--", "-odd/plain"); code != 0 {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, code := b.whynot(side{}, "record", "--", "./only-relative.sh"); code != 0 {
		t.Errorf("exit %d\n%s", code, out)
	}
	// It is not there when the job starts in the home folder, and that is all.
	b.write("proj/only-relative.sh", "#!/bin/sh\n[ \"$0\" = ./only-relative.sh ]\n")
	os.Remove(b.dir + "/only-relative.sh")
	out, code := b.whynot(side{cwd: "proj"}, "cron", "--yes", "--", "./only-relative.sh")
	if code != 1 || !strings.Contains(out, "it runs in") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestProgramForAnotherMachine(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("tool", "\x7fELF\x02\x01\x01\x00\xff\xff\xff\xff\ntouch ran\n")
	b.write("packed", "touch unpacked; exit 0\n\x00\x01\x02")
	for _, sh := range []string{"/bin/sh", "/bin/bash", "/bin/fish"} {
		s := side{env: []string{"SHELL=" + sh, "X=1"}}
		out, code := b.whynot(s, "record", "-o", "r.json", "--", "./tool")
		if code != 126 || !strings.Contains(out, "./tool: cannot run this program") {
			t.Errorf("%s: exit %d\n%s", sh, code, out)
		}
		if out, code := b.whynot(s, "cron", "--yes", "--", b.dir+"/tool"); code != 3 || !strings.Contains(out, "cannot run this program") {
			t.Errorf("%s: exit %d\n%s", sh, code, out)
		}
	}
	if exists(b.dir + "/ran") {
		t.Error("a shell ran the program as a script")
	}
	if out, code := b.whynot(side{}, "record", "--", "./packed"); code != 0 || !exists(b.dir+"/unpacked") {
		t.Errorf("a script with data at the end: exit %d\n%s", code, out)
	}
}

func TestProgramThisAccountMayNotRun(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may run anything")
	}
	t.Parallel()
	b := newBox(t)
	b.write("a/faketool", "#!/bin/sh\necho a\n")
	b.write("b/faketool", "#!/bin/sh\necho b\n")
	if err := os.Chmod(b.dir+"/a/faketool", 0o655); err != nil { // only others may run it
		t.Fatal(err)
	}
	if out, code := b.whynot(side{env: []string{"PATH=@/a:@/b:/usr/bin:/bin"}}, "record", "--", "faketool"); code != 0 || !strings.HasPrefix(out, "b\n") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, code := b.whynot(side{env: []string{"PATH=@/a:/usr/bin:/bin"}}, "record", "--", "faketool"); code != 126 || !strings.Contains(out, "ermission denied") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// With a terminal, a signal sent to whynot alone still has to reach the
// command, and Ctrl-C has to reach it only once.
func TestSignalsWithATerminal(t *testing.T) {
	t.Parallel()
	for name, send := range map[string]func(*exec.Cmd, *os.File) error{
		"INT to whynot":  func(c *exec.Cmd, _ *os.File) error { return c.Process.Signal(syscall.SIGINT) },
		"QUIT to whynot": func(c *exec.Cmd, _ *os.File) error { return c.Process.Signal(syscall.SIGQUIT) },
		"Ctrl-C":         func(_ *exec.Cmd, f *os.File) error { _, err := f.WriteString("\x03"); return err },
		`Ctrl-\`:         func(_ *exec.Cmd, f *os.File) error { _, err := f.WriteString("\x1c"); return err },
	} {
		if signal.Ignored(syscall.SIGINT) && (name == "INT to whynot" || name == "Ctrl-C") {
			continue // the tests run in the background, and that is passed on too
		}
		b := newBox(t)
		cmd := exec.Command(self, "record", "-o", "r.json", "--", "/bin/sh", "-c",
			"ulimit -c 0; trap 'echo got >> got' INT QUIT; touch ready; while [ ! -f stop ]; do sleep 0.1; done; exit 9")
		cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
		f, err := pty.Start(cmd)
		if err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.Copy(io.Discard, f) }()
		waitFor(t, "the command", func() bool { return exists(b.dir + "/ready") })
		for i := 1; i <= 2; i++ {
			if err := send(cmd, f); err != nil {
				t.Fatal(err)
			}
			waitFor(t, name, func() bool { got, _ := os.ReadFile(b.dir + "/got"); return len(got) >= 4*i })
			time.Sleep(800 * time.Millisecond) // for one too many
		}
		b.write("stop", "")
		_ = cmd.Wait()
		f.Close()
		got, _ := os.ReadFile(b.dir + "/got")
		if code := cmd.ProcessState.ExitCode(); code != 9 || len(got) != 8 {
			t.Errorf("%s twice: exit %d, the command got %d", name, code, len(got)/4)
		}
	}
}

// Cancelling a CI job signals whynot alone, with no terminal.
func TestRecordPassesSignalsOn(t *testing.T) {
	t.Parallel()
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGUSR1} {
		if signal.Ignored(s) {
			continue // the tests run in the background, and that is passed on too
		}
		b := newBox(t)
		cmd := exec.Command(self, "record", "-o", "r.json", "--", "/bin/sh", "-c",
			"trap 'echo got it; exit 9' INT QUIT TERM USR1; touch ready; i=0; while [ $i -lt 100 ]; do sleep 0.1; i=$((i+1)); done")
		cmd.Dir = b.dir
		cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 100 && !exists(b.dir+"/ready"); i++ {
			time.Sleep(50 * time.Millisecond)
		}
		_ = cmd.Process.Signal(s)
		_ = cmd.Wait()
		if code := cmd.ProcessState.ExitCode(); code != 9 || !strings.Contains(out.String(), "got it") {
			t.Errorf("%v: exit %d, %q", s, code, out.String())
		}
	}
}

func running(pid string) bool {
	pid = strings.TrimSpace(pid)

	if runtime.GOOS == "linux" {
		data, err := os.ReadFile("/proc/" + pid + "/stat")
		if err != nil {
			return false
		}

		stat := strings.TrimSpace(string(data))
		idx := strings.LastIndex(stat, ")")
		if idx == -1 {
			return false
		}

		fields := strings.Fields(stat[idx+1:])
		if len(fields) == 0 {
			return false
		}

		return fields[0] != "Z" && fields[0] != "X"
	}

	state, err := exec.Command(
		"ps", "-o", "stat=", "-p", pid,
	).Output()
	if err != nil {
		return false
	}

	s := strings.TrimSpace(string(state))
	return s != "" && !strings.HasPrefix(s, "Z")
}

// Closing the terminal must not leave a test run going.
func TestSignalsEndTheTestRun(t *testing.T) {
	t.Parallel()
	for _, s := range []syscall.Signal{syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGINT} {
		if signal.Ignored(s) {
			continue
		}
		b := newBox(t)
		b.write("job.sh", "#!/bin/sh\necho $$ > pid.new; mv pid.new pid\nexec sleep 300\n")
		cmd := exec.Command(self, "cron", "--yes", "--", b.dir+"/job.sh")
		cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "X=1"}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the test run", func() bool { return exists(b.dir + "/pid") })
		_ = cmd.Process.Signal(s)
		_ = cmd.Wait()
		pid, _ := os.ReadFile(b.dir + "/pid")
		if running(string(pid)) {
			t.Errorf("%v: the test run is still going", s)
			_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
		}
		if code := cmd.ProcessState.ExitCode(); code != 3 {
			t.Errorf("%v: exit %d", s, code)
		}
	}
	// nohup asks for the opposite.
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\ntouch ready; sleep 1\n")
	cmd := exec.Command("/bin/sh", "-c", `trap "" HUP; exec "$0" cron --yes -- "$1"`, self, b.dir+"/job.sh")
	cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "X=1"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the test run", func() bool { return exists(b.dir + "/ready") })
	_ = cmd.Process.Signal(syscall.SIGHUP)
	_ = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 0 {
		t.Errorf("under nohup: exit %d", code)
	}
}

// A test run must not leave a program behind, even one in its own session.
func TestSetsidDoesNotSurvive(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil || runtime.GOOS != "linux" {
		t.Skip("needs Linux and setsid")
	}
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\nsetsid sh -c 'echo $$ >> pids; (sleep 300; true) & echo $! >> pids; sleep 300; true' &\nwhile [ ! -s pids ]; do sleep 0.05; done\nsleep 0.2\n[ -n \"$FOO\" ] || sleep 300\n")
	out, code := b.whynot(side{env: []string{"FOO=1"}}, "cron", "--yes", "--timeout", "4s", "--max-runs", "3", "--", b.dir+"/job.sh")
	pids, _ := os.ReadFile(b.dir + "/pids")
	if len(strings.Fields(string(pids))) < 4 {
		t.Fatalf("exit %d, started %q\n%s", code, pids, out)
	}
	for _, p := range strings.Fields(string(pids)) {
		if running(p) {
			t.Errorf("%s is still running", p)
			_ = exec.Command("kill", "-9", p).Run()
		}
	}
}

// "sleep 9 & exec whynot" makes whynot the parent of a program that is not its
// own, and that program can start others while whynot works.
func TestEarlierProgramsSurvive(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\ni=0; while [ ! -s late ] && [ $i -lt 100 ]; do sleep 0.1; i=$((i+1)); done\nsleep 0.2\n")
	cmd := exec.Command("/bin/sh", "-c", `sleep 300 & echo $! > early
		(sleep 1; (sleep 300 & echo $! > late.new; mv late.new late)) &
		exec "$0" cron --yes -- "$1"`, self, b.dir+"/job.sh")
	cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "X=1"}
	if err := cmd.Run(); err != nil {
		t.Error(err)
	}
	for _, f := range []string{"early", "late"} {
		pid, _ := os.ReadFile(b.dir + "/" + f)
		if len(pid) == 0 || !running(string(pid)) {
			t.Errorf("whynot ended the %s program", f)
			continue
		}
		_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
	}
}
