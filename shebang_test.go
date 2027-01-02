package main

import (
	"strings"
	"testing"
)

func TestShebangClue(t *testing.T) {
	needsUnix(t, "programs that a #! line can name")
	b := newBox(t)
	b.write("i.py", "#!/opt/none/python3\nprint(1)\n")
	b.write("my job.py", "#! /opt/none/python3 -u\nprint(1)\n")
	b.write("env.py", "#!/usr/bin/env no-such-python\nprint(1)\n")
	b.write("good.sh", "#!/bin/sh\necho hi\n")
	b.write("windows.sh", "#!/opt/none/sh\r\necho hi\r\n")
	b.write("odd.sh", "#!/opt/`none`\necho hi\n")
	b.write("relative.sh", "#!none/sh\necho hi\n")
	b.write("empty.sh", "#!\necho hi\n")
	b.write("plain.txt", "hello\n")
	i := b.dir + "/i.py"
	for output, want := range map[string]string{
		"fork/exec " + i + ": no such file or directory":                                      "`" + i + "` exists, but its first line runs `/opt/none/python3`, which does not exist here.",
		"/tmp/j.sh: 2: " + i + ": not found":                                                  "`" + i + "` exists",
		"/tmp/j.sh: line 2: " + i + ": not found":                                             "`" + i + "` exists",
		"/tmp/j.sh: line 2: " + i + ": cannot execute: required file not found":               "`" + i + "` exists",
		"i.py: /opt/none/python3: bad interpreter: No such file or directory":                 "`i.py` exists",
		"bash: line 1: ./i.py: /opt/none/python3: bad interpreter: No such file or directory": "`./i.py` exists",
		"starting\nj.sh: 2: ./i.py: not found\ndone":                                          "`./i.py` exists",
		"j.sh: 2: ./my job.py: not found":                                                     "`./my job.py` exists, but its first line runs `/opt/none/python3`,",

		// env exists, and says what it cannot find.
		"j.sh: 2: ./env.py: not found": "",
		// Windows line endings have their own clue.
		"j.sh: 2: ./windows.sh: not found": "",
		// The program is there, or the script is not.
		"j.sh: 2: ./good.sh: not found":                  "",
		"j.sh: 2: ./gone.py: not found":                  "",
		"fork/exec ./gone.py: no such file or directory": "",
		// Nothing certain to say about these.
		"j.sh: 2: ./odd.sh: not found":         "",
		"j.sh: 2: ./relative.sh: not found":    "",
		"j.sh: 2: ./empty.sh: not found":       "",
		"j.sh: 2: ./plain.txt: not found":      "",
		"cat: i.py: No such file or directory": "",
		"scp: i.py: not found":                 "", // on the other machine
	} {
		if got := shebangClue(output, b.dir); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", output, got, want)
		}
	}
	// After a cd, a relative path starts somewhere else. A full path does not.
	if got := shebangClue("j.sh: 2: ./i.py: not found", ""); got != "" {
		t.Error(got)
	}
	if got := shebangClue("j.sh: 2: "+i+": not found", ""); got == "" {
		t.Error("no clue for a full path")
	}
}

func TestShebangClueIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("i.py", "#!/opt/none/python3\nprint(1)\n")
	b.write("env.py", "#!/usr/bin/env no-such-python\nprint(1)\n")
	b.write("windows.sh", "#!/opt/none/sh\r\necho hi\r\n")
	b.write("job.sh", "#!/bin/sh\n./i.py\n")
	const clue = "` exists, but its first line runs `/opt/none/python3`, which does not exist here."
	for _, args := range [][]string{{b.dir + "/i.py"}, {"./job.sh"}} {
		out, _ := b.whynot(side{}, append([]string{"cron", "--yes", "--"}, args...)...)
		if !strings.Contains(out, "A clue, not proven: `") || !strings.Contains(out, clue) {
			t.Errorf("%q\n%s", args, out)
		}
	}
	for _, script := range []string{"./env.py", "./windows.sh"} {
		if out, _ := b.whynot(side{}, "cron", "--yes", "--", script); strings.Contains(out, "its first line runs") {
			t.Errorf("%s\n%s", script, out)
		}
	}
	b.write("log.txt", "job.sh: line 2: ./i.py: cannot execute: required file not found\n")
	if out, _ := b.whynot(side{}, "summary", "--exit", "127", "log.txt"); !strings.Contains(out, "**A clue, not proven:** `./i.py"+clue) {
		t.Error(out)
	}
	b.write("log.txt", "bash: ./windows.sh: /opt/none/sh^M: bad interpreter: No such file or directory\n")
	if out, _ := b.whynot(side{}, "summary", "--exit", "126", "log.txt"); !strings.Contains(out, "Windows line endings") || strings.Contains(out, "its first line runs") {
		t.Error(out)
	}
}
