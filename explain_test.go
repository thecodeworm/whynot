package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Windows ignores the case of a name, and has no umask and no open-file limit.
func TestRecordingsFromWindows(t *testing.T) {
	from := func(system string, env map[string]string) Snapshot {
		s := Snapshot{OS: system, Context: Context{Argv: []string{"x"}, Env: env, Umask: 0o022}}
		if system == "linux" {
			s.Context.Umask, s.Context.NoFile = 0o077, 1024
		}
		return s
	}
	for _, c := range []struct{ good, bad, want string }{
		{"windows", "windows", "MODE"},
		{"linux", "linux", "MODE Mode SYSTEMROOT SystemRoot"},
		{"windows", "linux", "MODE Mode SYSTEMROOT SystemRoot"},
		{"linux", "windows", "MODE Mode SYSTEMROOT SystemRoot"},
	} {
		good := from(c.good, map[string]string{"SYSTEMROOT": "x", "MODE": "a"})
		bad := from(c.bad, map[string]string{"SystemRoot": "x", "Mode": "b"})
		var names []string
		_, _, factors, _, _ := compare(good, bad, "", nil, true)
		for _, f := range factors {
			names = append(names, f.Name)
		}
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("%s and %s: got %q, want %q", c.good, c.bad, got, c.want)
		}
	}

	b := newBox(t)
	host, _ := os.Hostname()
	b.write("good.json", `{"version":1,"host":"`+host+`","os":"linux","context":{"argv":["x"],"cwd":"/","env":{}}}`)
	b.write("bad.json", `{"version":1,"host":"`+host+`","os":"windows","exit_code":1,"context":{"argv":["x"],"cwd":"/","env":{}}}`)
	if out, code := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json"); code != 2 || !strings.Contains(out, "one recording is from Windows and the other is not") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// PATH looks different on Windows, and a recording can be read anywhere.
func TestPathOfAnotherSystem(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	save := func(name, system, path string) Snapshot {
		s := Snapshot{Version: 1, Host: "other", OS: system, Context: Context{Cwd: "/", Env: map[string]string{"PATH": path}}}
		body, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		b.write(name, string(body))
		return s
	}
	for _, c := range []struct {
		goodOS, good, badOS, bad string
		folders                  [2]int
		onlyGood, onlyBad        []string
	}{
		{"windows", `C:\Common;C:\First`, "windows", `C:\Common;C:\Second`, [2]int{2, 2}, []string{`C:\First`}, []string{`C:\Second`}},
		{"windows", `"D:\a;b";C:\Common;;`, "windows", `C:\Common`, [2]int{2, 1}, []string{`"D:\a;b"`}, nil},
		{"linux", "/common:/a;b", "darwin", "/common:", [2]int{2, 2}, []string{"/a;b"}, []string{""}},
		{"windows", `C:\Common;C:\First`, "linux", "/common:/second", [2]int{2, 2}, []string{`C:\Common`, `C:\First`}, []string{"/common", "/second"}},
	} {
		good, bad := save("good.json", c.goodOS, c.good), save("bad.json", c.badOS, c.bad)
		want := fmt.Sprintf("%-24s %-34s %s\n", "PATH", fmt.Sprintf("%d folders", c.folders[0]), fmt.Sprintf("%d folders", c.folders[1]))
		for _, d := range c.onlyGood {
			want += "  only in good.json: " + d + "\n"
		}
		for _, d := range c.onlyBad {
			want += "  only in bad.json: " + d + "\n"
		}
		if c.goodOS != c.badOS {
			want += fmt.Sprintf("\nDifferences whynot cannot switch:\n  - machine: other (%s/) vs other (%s/)\n", c.goodOS, c.badOS)
		}
		if out, code := b.whynot(side{}, "diff", "good.json", "bad.json"); code != 0 || !strings.HasSuffix(out, want) {
			t.Errorf("exit %d, want\n%s\ngot\n%s", code, want, out)
		}
		if out := setupDiff(good, bad, ""); !strings.HasSuffix(out, "PATH folders only where it works:\n  "+strings.Join(c.onlyGood, ", ")+"\n") {
			t.Errorf("summary: %s", out)
		}
	}
}

func TestLostProgram(t *testing.T) {
	needsUnix(t, "programs without an extension")
	b := newBox(t)
	b.write("fake_dump", "#!/bin/sh\nexit 0\n")
	fixed := Context{Env: map[string]string{"PATH": b.dir}}
	for _, output := range []string{
		"zsh: command not found: fake_dump",
		"sh: 1: fake_dump: not found",
		"bash: fake_dump: command not found",
		"env: ‘fake_dump’: No such file or directory",
		"FileNotFoundError: [Errno 2] No such file or directory: 'fake_dump'",
		`exec: "fake_dump": executable file not found in $PATH`,
		"fish: Unknown command: fake_dump",
		"'fake_dump' is not recognized as an internal or external command,\noperable program or batch file.",
		"fake_dump : The term 'fake_dump' is not recognized as the name of a cmdlet, function, script file, or operable program.",
		"fake_dump: The term 'fake_dump' is not recognized as a name of a cmdlet, function, script file, or executable program.",
	} {
		if got := lostProgram(output, fixed); got != "fake_dump" {
			t.Errorf("%q: got %q, want fake_dump", output, got)
		}
	}
	if got := lostProgram("fish: Unknown command: fakemissing", fixed); got != "" {
		t.Errorf("program missing in both setups: got %q", got)
	}
	b.write("faketool", "#!/bin/sh\nexit 0\n")
	if got := lostProgram("Error: spawn faketool ENOENT", fixed); got != "faketool" {
		t.Errorf("Node spawn error: got %q, want faketool", got)
	}
}

func TestWindowsNotFoundClue(t *testing.T) {
	for _, output := range []string{
		"'nodex' is not recognized as an internal or external command,\noperable program or batch file.",
		"nodex : The term 'nodex' is not recognized as the name of a cmdlet, function, script file, or operable program.",
		"nodex: The term 'nodex' is not recognized as a name of a cmdlet, function, script file, or executable program.",
	} {
		if got := clue(output, failing{code: 1}); !strings.Contains(got, "`nodex`") {
			t.Errorf("clue(%q) = %q, want it to contain `nodex`", output, got)
		}
	}
}

func TestNodeSpawnClue(t *testing.T) {
	got := clue("Error: spawn faketool ENOENT", failing{})
	for _, want := range []string{"`faketool`", "working folder", "Node's ENOENT can mean"} {
		if !strings.Contains(got, want) {
			t.Errorf("clue = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "is not installed there") {
		t.Errorf("clue guesses the program is missing: %q", got)
	}

	for _, output := range []string{
		"Error: ENOENT: no such file or directory, open 'x.txt'",
		"Error: spawn /opt/app/run ENOENT",
	} {
		if got := clue(output, failing{code: 1}); got != "" {
			t.Errorf("clue(%q) = %q, want no program clue", output, got)
		}
	}
}

func TestFailedToRunCommandClue(t *testing.T) {
	for _, output := range []string{
		"timeout: failed to run command 'faketool': No such file or directory",
		"nohup: failed to run command ‘faketool’: No such file or directory",
	} {
		if got := clue(output, failing{code: 127}); !strings.Contains(got, "`faketool`") {
			t.Errorf("clue(%q) = %q, want it to contain `faketool`", output, got)
		}
	}
	if got := clue("timeout: failed to run command 'faketool': Permission denied", failing{code: 127}); got != "" {
		t.Errorf("clue = %q, want no clue", got)
	}
}

func TestMakeXargsClue(t *testing.T) {
	for _, output := range []string{
		"make: faketool: No such file or directory",
		"make[1]: faketool: No such file or directory",
		"xargs: faketool: No such file or directory",
	} {
		if got := clue(output, failing{code: 127}); !strings.Contains(got, "`faketool`") {
			t.Errorf("clue(%q) = %q, want it to contain `faketool`", output, got)
		}
	}
	if got := clue("cat: notes.txt: No such file or directory", failing{code: 1}); got != "" {
		t.Errorf("clue = %q, want no clue", got)
	}
}

func TestReplayStdin(t *testing.T) {
	needsUnix(t, "piped input")
	b := newBox(t)
	b.write("read-it.sh", "#!/bin/sh\nif [ \"$(cat)\" = hello ]; then exit 0; else exit 1; fi\n")

	c := Context{Argv: []string{"./read-it.sh"}, Cwd: b.dir, Env: map[string]string{"PATH": "/usr/bin:/bin"}, TTY: [3]bool{false, false, false}}

	// Without stdin: the command gets no input and fails.
	r := replay(t.Context(), c, 10*time.Second, nil, nil)
	if r.passed() {
		t.Error("without stdin: replay should fail")
	}

	// With stdin: the command gets the input and passes.
	r = replay(t.Context(), c, 10*time.Second, nil, []byte("hello\n"))
	if !r.passed() {
		t.Errorf("with stdin: replay should pass, got code=%d problem=%q output=%q", r.Code, r.Problem, r.Output)
	}
}

func TestExplainStdinFlag(t *testing.T) {
	needsUnix(t, "piped input")
	t.Parallel()
	b := newBox(t)
	b.write("read-it.sh", "#!/bin/sh\nif [ \"$(cat)\" = hello ]; then exit 0; else exit 1; fi\n")

	// Record good (with stdin, passes)
	cmd := exec.Command(self, "record", "-o", "good.json", "--", "./read-it.sh")
	cmd.Dir = b.dir
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "WHYNOT_DIR=" + b.dir + "/store", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "VAR=good"}
	cmd.Stdin = strings.NewReader("hello\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("record good with stdin: %v\n%s", err, out)
	}

	// Record bad (without stdin, fails)
	cmd = exec.Command(self, "record", "-o", "bad.json", "--", "./read-it.sh")
	cmd.Dir = b.dir
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "WHYNOT_DIR=" + b.dir + "/store", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "VAR=bad"}
	if _, err := cmd.CombinedOutput(); err == nil {
		t.Fatal("record bad without stdin should fail")
	}

	// Explain without --stdin: good recording fails here too (no stdin)
	out, _ := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
	if !strings.Contains(out, "good-fails") {
		t.Errorf("without --stdin: want good-fails, got:\n%s", out)
	}

	// Explain with --stdin: both pass with stdin
	b.write("stdin.txt", "hello\n")
	out, _ = b.whynot(side{}, "explain", "--yes", "--stdin", "stdin.txt", "good.json", "bad.json")
	if !strings.Contains(out, "bad-passes") {
		t.Errorf("with --stdin: want bad-passes, got:\n%s", out)
	}
}
