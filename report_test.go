package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type shellFuzzProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	out    *bufio.Reader
	stderr *synchronizedBuffer
	mu     sync.Mutex
}

type synchronizedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}

func startShellFuzzProcess(path string) (*shellFuzzProcess, error) {
	cmd := exec.Command(path, "-s")
	stderr := new(synchronizedBuffer)
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &shellFuzzProcess{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout), stderr: stderr}, nil
}

func (s *shellFuzzProcess) roundTrip(script string, values []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeDone := make(chan error, 1)
	readDone := make(chan error, 1)
	go func() {
		_, err := io.WriteString(s.stdin, "(\n"+script+"\n)\nprintf '__whynot_fuzz_end__\\000';\n")
		writeDone <- err
	}()
	go func() {
		readDone <- s.readResponse(values)
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	var writeErr, readErr error
	for writeDone != nil || readDone != nil {
		select {
		case writeErr = <-writeDone:
			writeDone = nil
			if writeErr != nil {
				_ = s.cmd.Process.Kill()
			}
		case readErr = <-readDone:
			readDone = nil
			if readErr != nil {
				_ = s.cmd.Process.Kill()
			}
		case <-timer.C:
			if err := s.cmd.Process.Kill(); err != nil {
				return fmt.Errorf("shell response timed out (kill shell: %v)", err)
			}
			return fmt.Errorf("shell response timed out")
		}
	}
	if readErr != nil {
		if output := strings.TrimSpace(s.stderr.String()); output != "" {
			return fmt.Errorf("%w (shell stderr: %s)", readErr, output)
		}
		return readErr
	}
	return writeErr
}

func (s *shellFuzzProcess) readResponse(values []string) error {
	var mismatch string
	// Check the marker only after the expected values; it is valid data too.
	for i := 0; i <= len(values); i++ {
		got, err := s.out.ReadBytes(0)
		if err != nil {
			return err
		}
		got = got[:len(got)-1]
		if i == len(values) {
			if string(got) != "__whynot_fuzz_end__" {
				return fmt.Errorf("missing end marker: got %q", got)
			}
		} else if string(got) != values[i] && mismatch == "" {
			mismatch = fmt.Sprintf("value %d: got %q, want %q", i, got, values[i])
		}
	}
	if mismatch != "" {
		return fmt.Errorf("%s", mismatch)
	}
	return nil
}

func (s *shellFuzzProcess) close() error {
	closeErr := s.stdin.Close()
	waitErr := s.cmd.Wait()
	if closeErr != nil {
		return closeErr
	}
	return waitErr
}

func TestShellFuzzRoundTripLargeBatch(t *testing.T) {
	needsUnix(t, "sh")
	path, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is unavailable")
	}
	process, err := startShellFuzzProcess(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := process.close(); err != nil {
			t.Errorf("close sh fuzz shell: %v", err)
		}
	})
	values := []string{"__whynot_fuzz_end__"}
	var script strings.Builder
	script.WriteString("printf '%s\\000' ")
	script.WriteString(shellQuote(values[0]))
	script.WriteString(";\n")
	for range 64 {
		value := strings.Repeat("x", longestCopy)
		values = append(values, value)
		script.WriteString("printf '%s\\000' ")
		script.WriteString(shellQuote(value))
		script.WriteString(";\n")
	}
	if err := process.roundTrip(script.String(), values); err != nil {
		t.Fatal(err)
	}
}

// FuzzShellValue batches NUL-separated values through each available shell.
// It starts with TestShellValue's cases and skips intentional placeholders.
func FuzzShellValue(f *testing.F) {
	needsUnix(f, "sh")
	f.Add([]byte(strings.Join([]string{"plain", "", "a b", "it's", "one\ntwo", "tab\tand \\n 50%\n'x'", "\n", "ends\n\n", "caf\xe9", "\x1b[31mred", "a\u202eb\u00a0", "日本\n語", "$(x) `y` $z\n!", "-\xe30", "+\x01", "=RR", "__whynot_fuzz_end__", strings.Repeat("x", 3000)}, "\x00")))
	const maxBatchValues = 8
	shells := make(map[string]*shellFuzzProcess)
	for _, sh := range []string{"sh", "bash", "zsh"} {
		path, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		process, err := startShellFuzzProcess(path)
		if err != nil {
			f.Fatalf("start %s for fuzzing: %v", sh, err)
		}
		shells[sh] = process
	}
	defer func() {
		for sh, process := range shells {
			if err := process.close(); err != nil {
				f.Errorf("close %s fuzz shell: %v", sh, err)
			}
		}
	}()
	lastBatch := make(map[string][]byte)
	f.Fuzz(func(t *testing.T, batch []byte) {
		if len(batch) > maxBatchValues*longestCopy {
			batch = batch[:maxBatchValues*longestCopy]
		}
		values := strings.Split(string(batch), "\x00")
		valid := values[:0]
		for _, v := range values {
			if len(valid) == maxBatchValues {
				break
			}
			if len(v) > longestCopy {
				continue
			}
			valid = append(valid, v)
		}
		for _, sh := range []string{"sh", "bash", "zsh"} {
			process, ok := shells[sh]
			if !ok {
				continue
			}
			var script strings.Builder
			var want []string
			for _, v := range valid {
				text, note := shellValue(v)
				if text == missing || note == tooLong || len(text) > longestCopy || (note == needsBash && sh == "sh") {
					continue
				}
				if !printable(text) {
					t.Errorf("%q: %q can change a terminal", v, text)
				}
				script.WriteString("export V=")
				script.WriteString(text)
				script.WriteString("; printf '%s\\000' \"$V\";\n")
				want = append(want, v)
			}
			if script.Len() == 0 {
				continue
			}
			if err := process.roundTrip(script.String(), want); err != nil {
				t.Fatalf("%s: batch round-trip failed for input %q (previous input %q): %v", sh, batch, lastBatch[sh], err)
			}
			lastBatch[sh] = append(lastBatch[sh][:0], batch...)
		}
	})
}

// FuzzCrontabValue starts with the values that normal tests cover. cron does
// not need to be running: a quoted line is read by removing matching outer
// quotes, while an unquoted line keeps all of its characters.
func FuzzCrontabValue(f *testing.F) {
	for _, v := range []string{"a b", "50%", "it's \"ok\"", "a # b", `a\`, "", "  x", `"a" b`, "'a'", "x ", "a\nb", "\tx", `"it's"`} {
		f.Add(v)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if strings.IndexByte(v, 0) >= 0 {
			return
		}
		line, ok := crontabValue(v)
		if !ok {
			return
		}
		if strings.ContainsAny(line, "\r\n") {
			t.Errorf("%q: line %q has a line break", v, line)
		}
		read := line
		if len(read) >= 2 && ((read[0] == '"' && read[len(read)-1] == '"') || (read[0] == '\'' && read[len(read)-1] == '\'')) {
			read = read[1 : len(read)-1]
		}
		if read != v {
			t.Errorf("%q: line %q reads back %q", v, line, read)
		}
	})
}

// What a person copies has to hold the same value.
func TestShellValue(t *testing.T) {
	needsUnix(t, "sh")
	for _, v := range []string{"plain", "", "a b", "it's", "one\ntwo", "tab\tand \\n 50%\n'x'", "\n", "ends\n\n", "caf\xe9", "\x1b[31mred", "a\u202eb\u00a0", "日本\n語", "$(x) `y` $z\n!", "-\xe30", "+\x01", "=RR"} {
		text, note := shellValue(v)
		if !printable(text) {
			t.Errorf("%q: %q can change a terminal", v, text)
		}
		shells := []string{"sh", "bash", "zsh"}
		if note == needsBash {
			shells = shells[1:]
		}
		for _, sh := range shells {
			path, err := exec.LookPath(sh)
			if err != nil {
				continue
			}
			out, err := exec.Command(path, "-c", "export V="+text+"; printf '%s.' \"$V\"").Output()
			if err != nil || string(out) != v+"." {
				t.Errorf("%s: %q as %s gives %q, %v", sh, v, text, out, err)
			}
		}
	}
	if text, note := shellValue(strings.Repeat("x", 3000)); text != missing || note != tooLong {
		t.Errorf("%.80q %q", text, note)
	}
}

// Checked against cron on Debian 13 and cronie on Fedora 45.
func TestCrontabValue(t *testing.T) {
	for v, want := range map[string]string{
		"a b": "a b", "50%": "50%", "it's \"ok\"": "it's \"ok\"", "a # b": "a # b", `a\`: `a\`,
		"": `""`, "  x": `"  x"`, `"a" b`: `'"a" b'`, "'a'": `"'a'"`,
		"x ": "none", "a\nb": "none", "\tx": "none", `"it's"`: "none",
	} {
		got, ok := crontabValue(v)
		if !ok {
			got = "none"
		}
		if got != want {
			t.Errorf("%q: got %s, want %s", v, got, want)
		}
	}
}

func TestFixesForUnusualValues(t *testing.T) {
	needsUnix(t, "lines for a Unix shell")
	long := strings.Repeat("x", 3000)
	for _, c := range []struct {
		name, value, place, want string
	}{
		{"NOTE", "one\ntwo", "github", `NOTE: "one\ntwo"`},
		{"NOTE", "one\ntwo", "systemd", `Environment="NOTE=one\ntwo"`},
		{"NOTE", "one\ntwo\n", "terminal", `export NOTE=$'one\ntwo\n'`},
		{"NOTE", "a ${{ b }}", "github", `NOTE: "a ${{ '${{' }} b }}"`},
		{"NOTE", " a", "cron", `NOTE=" a"`},
		{"NOTE", "a ", "cron", "export NOTE='a '"},
		{"NOTE", long, "cron", "too long to show here"},
		{"NOTE", long, "github", "too long to show here"},
		{"BASH_FUNC_greet%%", "() {  echo hi }", "cron", "define the function greet in the script itself"},
		{"BASH_FUNC_greet%%", "() {  echo hi }", "github", "define the function greet in the script itself"},
		{"BASH_FUNC_$(x)%%", "() {  echo hi }", "ssh", "define the function in the script itself"},
	} {
		got := fix(Factor{Kind: "env", Name: c.name, Good: ptr(c.value)}, c.place, Context{}, "")
		if !strings.Contains(got, c.want) || strings.Contains(got, long) {
			t.Errorf("%s for %.20q: %.300s", c.place, c.value, got)
		}
	}
	shell := Factor{Kind: "env", Name: "SHELL", Good: ptr("/usr/bin/zsh"), Bad: ptr("/bin/bash")}
	if got := fix(shell, "github", Context{Script: "true"}, ""); !strings.Contains(got, "shell: zsh {0}") || !strings.Contains(got, "install it") {
		t.Error(got)
	}
	shell.Good = ptr("/bin/bash")
	if got := fix(shell, "clean-ci", Context{Script: "true"}, ""); !strings.HasSuffix(got, "\n       shell: bash") {
		t.Error(got)
	}
	command := strings.Repeat("a", 500) + " END\nsecond line"
	if got := fix(Factor{Kind: "command", Good: &command}, "terminal", Context{}, ""); !strings.Contains(got, " END\n       second line") {
		t.Error(got)
	}
}

// The lines for systemd were checked with systemd-analyze verify, version 255.
func TestFixesInTheFormatOfThePlace(t *testing.T) {
	needsUnix(t, "systemd")
	cwd := func(good string) Factor {
		return Factor{Kind: "cwd", Name: "folder", Good: ptr(good), Bad: ptr("/srv")}
	}
	umask := Factor{Kind: "umask", Name: "umask", Good: ptr("077"), Bad: ptr("022")}
	files := Factor{Kind: "nofile", Name: "open-file limit", Good: ptr("4096"), Bad: ptr("1024")}
	noLimit := Factor{Kind: "nofile", Name: "open-file limit", Good: ptr("unlimited"), Bad: ptr("1024")}
	unset := Factor{Kind: "env", Name: "DEBUG", Bad: ptr("1")}
	for _, c := range []struct {
		f           Factor
		place, want string
	}{
		{cwd("/srv/app"), "systemd", "add to [Service]:\n       WorkingDirectory=/srv/app"},
		{cwd("/srv/my app"), "systemd", "add to [Service]:\n       WorkingDirectory=/srv/my app"}, // quotes would be a part of the path
		{cwd("/srv/50%"), "systemd", "add to [Service]:\n       WorkingDirectory=/srv/50%%"},
		{cwd("/srv/app "), "systemd", "a unit file cannot hold this folder, so go there near the top of the script:\n       cd '/srv/app '"},
		{cwd("/srv/a\nb"), "systemd", "a unit file cannot hold this folder, so go there near the top of the script:\n       cd \"$(printf '/srv/a\\nb')\""},
		{cwd("/srv/my app"), "github", "add it to the step:\n       working-directory: \"/srv/my app\""},
		{cwd("/srv/my app"), "clean-ci", "add it to the step:\n       working-directory: \"my app\""}, // the checkout is somewhere else there
		{cwd("/srv/" + strings.Repeat("x", 3000)), "systemd", "add to [Service]:\n       WorkingDirectory=" + missing + tooLong},
		{cwd("/srv/my app"), "cron", "cd '/srv/my app' && ...   (before the command)"},
		{umask, "systemd", "add to [Service]:\n       UMask=077"},
		{umask, "github", "umask 077   (before the command)"},
		{files, "systemd", "add to [Service]:\n       LimitNOFILE=4096"},
		{noLimit, "systemd", "add to [Service]:\n       LimitNOFILE=infinity"},
		{files, "github", "ulimit -n 4096   (before the command)"},
		{unset, "systemd", "add to [Service]:\n       UnsetEnvironment=DEBUG"},
		{unset, "github", "unset DEBUG   (before the command)"},
	} {
		if got := fix(c.f, c.place, Context{}, ""); got != c.want {
			t.Errorf("%s in %s:\n got %q\nwant %q", c.f.Name, c.place, got, c.want)
		}
	}
}

func TestPathCauses(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("old/tool", "#!/bin/sh\nexit 1\n")
	b.write("new/tool", "#!/bin/sh\nexit 0\n")
	b.write("tool2", "#!/bin/sh\nexit 0\n")
	b.write("job.sh", "#!/bin/sh\ntool\n")
	b.write("job2.sh", "#!/bin/sh\ntool2\n")
	for _, c := range []struct {
		script, good, bad string
		want              []string
	}{
		{"./job.sh", "@/new:/usr/bin:/bin", "@/old:@/new:/usr/bin:/bin", []string{"PATH also has @/old where it fails", "export PATH=@/new:/usr/bin:/bin"}},
		{"./job.sh", "@/new:@/old:/usr/bin:/bin", "@/old:@/new:/usr/bin:/bin", []string{"PATH lists folders in a different order"}},
		{"./job2.sh", "/usr/bin:/bin:", "/usr/bin:/bin", []string{"PATH is missing the current folder (an empty part), so `tool2` is not found", "export PATH=/usr/bin:/bin:\n"}},
	} {
		at := func(s string) string { return strings.ReplaceAll(s, "@", b.dir) }
		b.whynot(side{env: []string{"PATH=" + at(c.good)}}, "record", "-o", "good.json", "--", c.script)
		b.whynot(side{env: []string{"PATH=" + at(c.bad)}}, "record", "-o", "bad.json", "--", c.script)
		out, code := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
		for _, w := range c.want {
			if code != 0 || !strings.Contains(out, at(w)) {
				t.Errorf("%s with %s: exit %d, missing %q\n%s", c.script, c.bad, code, w, out)
			}
		}
	}
	mixed := Factor{Kind: "env", Name: "PATH", Good: ptr("/a:/b"), Bad: ptr("/b:/c")}
	if got := (printer{}).cause(mixed, "", "cron", false); strings.Contains(got, "order, so") {
		t.Error(got)
	}
}

// A script that reads its next result from a list, so that luck can be planned.
func TestLuckIsNotProof(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\nread -r r rest < list || exit 0\necho \"$rest\" > list\nexit \"${r:-0}\"\n")
	for name, c := range map[string]struct {
		results string
		found   bool
	}{
		// works, fails, works with everything, then the check: works, fails.
		"passes every other time": {"0 1 0 0 1 0 1 0 1 0 1 0 1 0 1 0 1 0 1 0 1", false},
		"lucky at first":          {"0 1 0 0 1 1 1 0 1 0 0 1", false},
		"lucky for long":          {"0 1 0 0 1 1 0 1 0 0 1 1 0 0", false},
		"never fails to fail":     {"0 1 0 0 1 1 0 1 0 0 1 1 0 0 1 0 1 1 0", true},
	} {
		b.write("list", "0\n")
		b.whynot(side{env: []string{"FOO=1"}}, "record", "-o", "good.json", "--", "./job.sh")
		b.write("list", "1\n")
		b.whynot(side{}, "record", "-o", "bad.json", "--", "./job.sh")
		b.write("list", c.results+"\n")
		out, _ := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
		if strings.Contains(out, "Proof:") != c.found || strings.Contains(out, "gave different results") == c.found {
			t.Errorf("%s:\n%s", name, out)
		}
	}
}

// The same setup is no reason to promise anything without a try.
func TestSameSetupIsTried(t *testing.T) {
	t.Parallel()
	if systemZone() != "UTC" {
		t.Skip("this machine's time zone is never the same as in CI")
	}
	b := newBox(t)
	b.write(".git/HEAD", "")
	shell := ciContext(Context{Cwd: b.dir}).Env["SHELL"]
	ci := side{setup: "umask 022", env: []string{"CI=true", "GITHUB_ACTIONS=true", "LANG=C.UTF-8", "SHELL=" + shell,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}}
	if out, code := b.whynot(ci, "ci", "--yes", "--", "true"); code != 0 || !strings.Contains(out, "It works there too: that setup is the same as this one (1 test run)") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, code := b.whynot(ci, "ci", "--yes", "--", "false"); code != 3 || !strings.Contains(out, "fails here too") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestClueOnlyNamesPrograms(t *testing.T) {
	needsUnix(t, "ls")
	f := failing{code: 1, c: Context{Cwd: "/", Env: map[string]string{"PATH": "/usr/bin:/bin"}}}
	for output, want := range map[string]string{
		"user sam: not found":                     "",
		"page index.html: not found":              "",
		"No such file or directory: 'config.txt'": "",
		"bash: ls: command not found":             "", // it is there
		"bash: faketool: command not found":       "`faketool` is not installed there",
	} {
		if got := clue(output, f); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
	f.code = 127
	if got := clue("sh: 1: faketool: not found", f); !strings.Contains(got, "`faketool`") {
		t.Error(got)
	}
}

func TestBashClue(t *testing.T) {
	needsUnix(t, "sh")
	b := newBox(t)
	b.write("bash.sh", "#!/bin/bash\n")
	b.write("env.sh", "#!/usr/bin/env bash\n")
	b.write("plain.sh", "#!/bin/sh\n")
	b.write("tool.py", "#!/usr/bin/env python3\n")
	const sure, unsure = "x: 2: [[: not found", "x: line 2: syntax error near unexpected token `('"
	for _, c := range []struct {
		argv         []string
		script       string
		output, want string
	}{
		{[]string{"./plain.sh"}, "", sure, "Try `#!/bin/bash` as the first line of the script."},
		{[]string{"./bash.sh"}, "", sure, "This is run with `bash`, so look for something in it that runs `sh`"},
		{[]string{"./bash.sh"}, "", unsure, ""}, // bash says that about a mistake
		{[]string{"./env.sh"}, "", unsure, ""},
		{[]string{"sh", "bash.sh"}, "", sure, "`sh` ignores the first line of a script it is given, so run it with `bash`"},
		{[]string{"sh", "-e", "bash.sh"}, "", sure, "`sh` ignores the first line"},
		{[]string{"./tool.py"}, "", sure, "Use `bash` there"},
		{nil, "[[ 1 ]]", sure, "bash -c"},
		{nil, "", sure, "If it is there already"},
		{[]string{"./plain.sh"}, "", "job.sh: 1: exec: -a: not found", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 1: a+=b: not found", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 1: disown: not found", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 1: compgen: not found", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 1: coproc: not found", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 2: Syntax error: Bad for loop variable", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 3: wait: Illegal option -n", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 4: read: Illegal option -s", "Try `#!/bin/bash`"},
		{[]string{"./plain.sh"}, "", "job.sh: 1: faketool: not found", ""},
	} {
		f := newFailing(Context{Argv: c.argv, Script: c.script, Cwd: b.dir, Env: map[string]string{"PATH": "/usr/bin:/bin"}}, 2)
		got := bashClue(c.output, f)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%v %q, %q: got %q", c.argv, c.script, c.output, got)
		}
	}
	// bashClue stays silent for a real program name; the full clue must still name it.
	f := newFailing(Context{Argv: []string{"./plain.sh"}, Cwd: b.dir, Env: map[string]string{"PATH": "/usr/bin:/bin"}}, 127)
	if got := clue("job.sh: 1: faketool: not found", f); !strings.Contains(got, "`faketool`") {
		t.Errorf("full clue: got %q", got)
	}
}

func TestColorOutput(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	run := func(s side) string {
		t.Helper()
		out, code := b.whynot(s, "cron", "--yes", "--", "true")
		if code != 0 || !strings.Contains(out, "It works") {
			t.Fatalf("exit %d: %q", code, out)
		}
		return out
	}

	// Match only codes ending in m. The progress line uses ESC[K.
	color := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	tty := run(side{tty: true})
	plain := run(side{tty: true, env: []string{"NO_COLOR=1"}})
	pipe := run(side{})
	if !color.MatchString(tty) {
		t.Errorf("expected color in a terminal: %q", tty)
	}
	if color.MatchString(plain) {
		t.Errorf("unexpected color with NO_COLOR=1: %q", plain)
	}
	if color.MatchString(pipe) {
		t.Errorf("unexpected color in a pipe: %q", pipe)
	}
	if stripped := color.ReplaceAllString(tty, ""); stripped != plain {
		t.Errorf("NO_COLOR changed the output: got %q, want %q", plain, stripped)
	}
}

func TestDumbTerminalHasNoEscapeCodes(t *testing.T) {
	t.Parallel()
	b := newBox(t)

	out, code := b.whynot(side{tty: true, env: []string{"TERM=dumb"}}, "cron", "--yes", "--", "true")
	if code != 0 {
		t.Fatalf("TERM=dumb: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "\033") {
		t.Errorf("TERM=dumb: output contains escape codes:\n%q", out)
	}

	out, code = b.whynot(side{tty: true, env: []string{"TERM=xterm"}}, "cron", "--yes", "--", "true")
	if code != 0 {
		t.Fatalf("TERM=xterm: exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "\033[") {
		t.Errorf("TERM=xterm: expected ANSI escape codes in TTY output:\n%q", out)
	}
}

func TestLocaleClues(t *testing.T) {
	for _, tc := range []struct{ output, want string }{
		{"UnicodeEncodeError: 'ascii' codec can't encode character '\\u2713' in position 0: ordinal not in range(128)", "LANG=C.UTF-8"},
		{"Traceback (most recent call last):\n  File \"a.py\", line 1\nUnicodeEncodeError: 'ascii' codec can't encode characters in position 0-3", "LANG=en_US.UTF-8"},
		{"UnicodeEncodeError: 'utf-8' codec can't encode surrogates", ""},
		{"UnicodeEncodeError: 'latin-1' codec can't encode character", ""},
		{"something else went wrong", ""},
	} {
		got := localeErrorClue(tc.output)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("localeErrorClue(%q) = %q, want %q", tc.output, got, tc.want)
		}
	}

	for _, tc := range []struct{ output, want string }{
		{"bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)", "LC_ALL=C.UTF-8"},
		{"bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8): No such file or directory", "LC_ALL=en_US.UTF-8"},
		{"-bash: warning: setlocale: LC_ALL: cannot change locale (en_GB.UTF-8)", "unset LC_ALL"},
		{"sh: warning: setlocale: LC_CTYPE: cannot change locale (UTF-8): No such file or directory", "changing `LANG` alone"},
		{"bash: warning: setlocale: LANG: cannot change locale (en_US.UTF-8)", "not installed on this machine"},
		{"warning: something else", ""},
		{"setlocale(LC_ALL, \"\")", ""},
	} {
		got := localeWarningClue(tc.output)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("localeWarningClue(%q) = %q, want %q", tc.output, got, tc.want)
		}
	}

	empty := t.TempDir()
	ctx := Context{Cwd: empty, Env: map[string]string{"PATH": empty}}
	const warning = "bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)\n"
	const asciiErr = "UnicodeEncodeError: 'ascii' codec can't encode character '\\u2713' in position 0: ordinal not in range(128)\n"

	for _, tc := range []struct {
		name        string
		report      Report
		recordedErr string
		recExit     int
		want        string
		notWant     string
	}{
		{
			name:        "bad-passes keeps node clue over setlocale warning",
			report:      Report{Status: "bad-passes", Failed: ctx},
			recordedErr: warning + "bash: node: command not found\n",
			recExit:     127,
			want:        "A clue, not proven: `node` is not installed there",
			notWant:     "not installed on this machine",
		},
		{
			name:    "same keeps node clue over setlocale warning",
			report:  Report{Status: "same", Failed: ctx, Failure: Result{Code: 127, Output: warning + "bash: node: command not found\n"}},
			recExit: 127,
			want:    "A clue, not proven: `node` is not installed there",
			notWant: "not installed on this machine",
		},
		{
			name:    "same keeps UnicodeEncodeError clue over setlocale warning",
			report:  Report{Status: "same", Failed: ctx, Failure: Result{Code: 1, Output: warning + asciiErr}},
			recExit: 1,
			want:    "Python cannot write non-ASCII text",
			notWant: "not installed on this machine",
		},
		{
			name:        "bad-passes shows setlocale warning when it is the only clue",
			report:      Report{Status: "bad-passes", Failed: ctx},
			recordedErr: warning,
			recExit:     1,
			want:        "A clue, not proven: the requested locale is not installed on this machine",
		},
		{
			name:    "good-fails shows setlocale warning when it is the only clue",
			report:  Report{Status: "good-fails", Failed: ctx, Failure: Result{Code: 1, Output: warning}},
			recExit: 1,
			want:    "A clue, not proven: the requested locale is not installed on this machine",
		},
	} {
		var buf bytes.Buffer
		(printer{w: &buf}).report(tc.report, tc.recExit, tc.recordedErr)
		got := buf.String()
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: missing %q in:\n%s", tc.name, tc.want, got)
		}
		if tc.notWant != "" && strings.Contains(got, tc.notWant) {
			t.Errorf("%s: unexpected %q in:\n%s", tc.name, tc.notWant, got)
		}
	}
}

func TestLocaleWarningDoesNotHideRecordedClue(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job", "#!/bin/sh\n[ -f ready ] && exit 0\necho 'bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)' >&2\necho 'bash: faketool: command not found' >&2\nexit 127\n")
	b.whynot(side{env: []string{"MODE=ci"}}, "record", "--", "./job")
	b.write("ready", "")
	b.whynot(side{}, "record", "--", "./job")
	out, code := b.whynot(side{}, "explain", "--yes")
	if code != 3 || !strings.Contains(out, "A clue, not proven: `faketool`") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestGoodFailsCommandHints(t *testing.T) {
	needsUnix(t, "programs without an extension")
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty-path")
	if err := os.Mkdir(emptyPath, 0o755); err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(dir, "backup.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		ctx  Context
		want string
		not  string
	}{
		{
			name: "local executable",
			ctx: Context{
				Argv: []string{"backup.sh"},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			want: "`backup.sh` is in this folder. Run it as `./backup.sh`.",
		},
		{
			name: "alias or function",
			ctx: Context{
				Argv: []string{"ll"},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			want: "If `ll` is an alias or a function, only your own shell knows it.",
		},
		{
			name: "explicit script path",
			ctx: Context{
				Argv: []string{"./backup.sh"},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			not: "only your own shell knows it",
		},

		{
			name: "missing relative Unix path",
			ctx: Context{
				Argv: []string{"./missing.sh"},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			not: "only your own shell knows it",
		},
		{
			name: "missing relative Windows path",
			ctx: Context{
				Argv: []string{`.\missing.ps1`},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			not: "only your own shell knows it",
		},
		{
			name: "absolute Windows backslash path",
			ctx: Context{
				Argv: []string{`C:\scripts\missing.ps1`},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			not: "only your own shell knows it",
		},
		{
			name: "absolute Windows slash path",
			ctx: Context{
				Argv: []string{`C:/scripts/missing.ps1`},
				Cwd:  dir,
				Env:  map[string]string{"PATH": emptyPath},
			},
			not: "only your own shell knows it",
		},
		{
			name: "shell command",
			ctx: Context{
				Script: "ll",
				Cwd:    dir,
				Env:    map[string]string{"PATH": emptyPath, "SHELL": "/bin/sh"},
			},
			not: "only your own shell knows it",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			p := printer{w: &out}
			p.report(Report{
				Status:  "good-fails",
				Failed:  tt.ctx,
				Failure: Result{Code: 127, Output: "ll: command not found"},
			}, 127, "")

			got := out.String()
			if tt.want != "" && !strings.Contains(got, tt.want) {
				t.Errorf("output does not contain %q:\n%s", tt.want, got)
			}
			if tt.not != "" && strings.Contains(got, tt.not) {
				t.Errorf("output unexpectedly contains %q:\n%s", tt.not, got)
			}
		})
	}
}

func TestLongErrorLineKeepsItsReason(t *testing.T) {
	long := "/tmp/" + strings.Repeat("é", 200) + "/tool: cannot run this program"
	got := lastLines(long, 5)
	if !strings.HasPrefix(got, "  | /tmp/é") || !strings.HasSuffix(got, "/tool: cannot run this program") {
		t.Errorf("an end of the line was cut off: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != len("  | ")+150+len("...") {
		t.Errorf("%d characters: %q", n, got)
	}
	if got := lastLines("tool: a\x1bb", 5); got != "  | tool: a?b" {
		t.Errorf("a short line changed: %q", got)
	}
}

// TestLongValuesThatDifferLookDifferent checks that two values whose difference
// is past the cut still look different, in diff and in explain, and that a long
// secret stays hidden.
func TestLongValuesThatDifferLookDifferent(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\n[ \"$API_URL\" = https://api.example.com/v1/regions/europe ]\n")

	good := side{env: []string{"API_URL=https://api.example.com/v1/regions/europe"}}
	if out, code := b.whynot(good, "record", "-o", "g.json", "--", "./job.sh"); code != 0 {
		t.Fatal(out)
	}
	bad := side{env: []string{"API_URL=https://api.example.com/v1/regions/america"}}
	b.whynot(bad, "record", "-o", "b.json", "--", "./job.sh") // it fails there, which is the point

	out, code := b.whynot(side{}, "diff", "g.json", "b.json")
	if code != 0 || !strings.Contains(out, "regions/europe") || !strings.Contains(out, "regions/america") {
		t.Errorf("exit %d, diff must tell the two values apart\n%s", code, out)
	}

	out, code = b.whynot(side{}, "explain", "--yes", "g.json", "b.json")
	if code != 0 || !strings.Contains(out, "regions/europe") || !strings.Contains(out, "regions/america") {
		t.Errorf("exit %d, explain must tell the two values apart\n%s", code, out)
	}

	// A secret that differs only at the end must stay hidden.
	b.write("job.sh", "#!/bin/sh\n[ \"$API_TOKEN\" = sk-live-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1 ]\n")
	secret := func(tail string) side {
		return side{env: []string{"API_TOKEN=sk-live-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + tail}}
	}
	b.whynot(secret("1"), "record", "-o", "sg.json", "--", "./job.sh")
	b.whynot(secret("2"), "record", "-o", "sb.json", "--", "./job.sh")
	for _, args := range [][]string{{"diff", "sg.json", "sb.json"}, {"explain", "--yes", "sg.json", "sb.json"}} {
		if out, _ := b.whynot(side{}, args...); strings.Contains(out, "sk-live") {
			t.Errorf("%s printed the secret\n%s", args[0], out)
		}
	}
	if out, _ := b.whynot(side{}, "explain", "--yes", "sg.json", "sb.json"); !strings.Contains(out, "hidden") {
		t.Errorf("explain must say the value is hidden\n%s", out)
	}
}

// TestShortValuesLookAsTheyDo checks that a short value is printed whole.
func TestShortValuesLookAsTheyDo(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\n[ \"$REGION\" = eu-west-1 ]\n")
	if out, code := b.whynot(side{env: []string{"REGION=eu-west-1"}}, "record", "-o", "g.json", "--", "./job.sh"); code != 0 {
		t.Fatal(out)
	}
	b.whynot(side{env: []string{"REGION=us-east-1"}}, "record", "-o", "b.json", "--", "./job.sh")
	out, code := b.whynot(side{}, "diff", "g.json", "b.json")
	if code != 0 || !strings.Contains(out, "eu-west-1") || !strings.Contains(out, "us-east-1") {
		t.Errorf("exit %d, short values must print whole\n%s", code, out)
	}
}

func TestLaunchdFix(t *testing.T) {
	needsUnix(t, "launchd jobs and plist files")
	got := fix(Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, "launchd", Context{}, "")
	if !strings.Contains(got, "<key>EnvironmentVariables</key>") || !strings.Contains(got, "<key>REGION</key>") || !strings.Contains(got, "<string>eu</string>") {
		t.Fatalf("unexpected launchd env fix: %s", got)
	}
	esc := fix(Factor{Kind: "env", Name: "QUERY", Good: ptr("a&b<c>d")}, "launchd", Context{}, "")
	if !strings.Contains(esc, "<string>a&amp;b&lt;c&gt;d</string>") {
		t.Fatalf("expected XML escaping in launchd fix: %s", esc)
	}
	sec := fix(Factor{Kind: "env", Name: "API_TOKEN", Good: ptr("supersecret"), Hidden: true}, "launchd", Context{}, "")
	if strings.Contains(sec, "supersecret") {
		t.Fatalf("secret leaked in launchd fix: %s", sec)
	}
	cwd := fix(Factor{Kind: "cwd", Good: ptr("/tmp/a&b")}, "launchd", Context{}, "")
	if !strings.Contains(cwd, "<key>WorkingDirectory</key>") || !strings.Contains(cwd, "<string>/tmp/a&amp;b</string>") {
		t.Fatalf("unexpected launchd cwd fix: %s", cwd)
	}
}

func TestDetectPlaceLaunchd(t *testing.T) {
	for _, env := range []map[string]string{
		{},
		{"XPC_SERVICE_NAME": "0"},
		{"TERM_PROGRAM": "Apple_Terminal"},
	} {
		if got := detectPlace(env); got == "launchd" {
			t.Fatalf("detectPlace(%v) = launchd, want non-launchd", env)
		}
	}
}
