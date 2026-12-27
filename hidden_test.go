package main

import (
	"strings"
	"testing"
)

func TestOddCharacters(t *testing.T) {
	for text, want := range map[string]string{
		"#!/bin/sh\r\necho\r\n":   "line 1 ends like a Windows file",
		"\ufeff#!/bin/sh\necho\n": "line 1 starts with an invisible mark",
		"a\necho\u00a0hi\n":       "line 2 has a non-breaking space",
		"ls \u200b/tmp\n":         "line 1 has an invisible character",
		"echo “hi”\n":             "line 1 has a curly quote",
		"ls –l\n":                 "line 1 has a long dash",
		"echo \"it’s – fine\u00a0\" # don’t – mind\n": "",
		"#!/bin/sh\necho 'plain – text' – x\n":        "",
		"ls -l --all\n": "",
		"cat <<EOF\nHe said “hi” – ok\nEOF\necho don’t\n": "line 4 has a curly quote",
		"cat <<-'END'\n\tit's “x”\n\tEND\ntrue\n":         "",
		"echo \"first\n“second” line\n\" 'a\n– b'\n":      "",
		"echo $'it\\'s' # “x”\necho \"a\n“b”\"\n":         "",
		"echo hi ${#x} $# “a”\n":                          "line 1 has a curly quote",
		"echo \"never closed”\nls\n":                      "line 1 has a curly quote",
		"cat <<< \"x\"\necho “a”\n":                       "line 2 has a curly quote",
	} {
		got := strings.Join(oddCharacters("job.sh", text), "\n")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", text, got)
		}
	}
	if got := oddCharacters("x", strings.Repeat("a\r\n", 9)); len(got) != 1 {
		t.Errorf("repeated: %q", got)
	}
}

// How macOS and Linux word it.
func TestWindowsClue(t *testing.T) {
	for output, want := range map[string]bool{
		"sh: ./c.sh: /bin/bash^M: bad interpreter: No such file or directory": true,
		"job.sh: line 2: $'\\r': command not found":                           true,
		"/usr/bin/env: ‘bash\\r’: No such file or directory":                  true,
		"job.sh: line 2: foo: command not found":                              false,
		"env: python3\\r: No such file or directory":                          true,
		"cat: C:\\reports: No such file or directory":                         false,
		"cat: 'a.txt'$'\\r': No such file or directory":                       true,
		"progress 50%\rprogress 100%\r\nfoo: not found":                       false,
	} {
		if got := windowsClue(output) != ""; got != want {
			t.Errorf("%q: got %v", output, got)
		}
	}
}

// A list with Windows line endings gives the same error as a script with them.
func TestWindowsClueDoesNotBlameTheScript(t *testing.T) {
	if got := windowsClue("cat: 'a.txt'$'\\r': No such file or directory"); !strings.Contains(got, "or a file with names that it reads") {
		t.Error(got)
	}
}

func TestShellFile(t *testing.T) {
	for args, want := range map[string]string{
		"odd.sh": "odd.sh", "-e odd.sh": "odd.sh", "-eu -o pipefail odd.sh": "odd.sh", "-euo pipefail odd.sh x": "odd.sh",
		"-x -- odd.sh": "odd.sh", "+x odd.sh": "odd.sh", "-c exit odd.sh": "", "-ec exit odd.sh": "", "-s odd.sh": "",
		"--norc odd.sh": "", "-o": "", "--": "", "-O extglob odd.sh": "",
	} {
		if got := shellFile(strings.Fields(args)); got != want {
			t.Errorf("sh %s: got %q, want %q", args, got, want)
		}
	}
}

func TestScriptIsChecked(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("win.sh", "#!/bin/sh\r\necho hi\r\n")
	b.write("copied", "#!/usr/bin/env -S bash -e\ncat\u00a0/etc/hosts\n")
	b.write("tool.py", "#!/usr/bin/env python3\nprint(“hi”)\n")
	b.write("fine.sh", "exit 1\n")
	b.write("odd.sh", "echo “hi”\nfalse\n")
	for _, c := range []struct {
		args       []string
		want, deny string
	}{
		{[]string{"./win.sh"}, "win.sh line 1 ends like a Windows file", ""},
		{[]string{"./copied"}, "copied line 2 has a non-breaking space", ""},
		{[]string{"sh", "copied"}, "shellcheck " + b.dir + "/copied", ""},
		{[]string{"./fine.sh"}, "shellcheck " + b.dir + "/fine.sh", "look at this"},
		{[]string{"./tool.py"}, "", "shellcheck"},
		{[]string{"sh", "-e", "odd.sh"}, "odd.sh line 1 has a curly quote", ""},
		{[]string{"sh", "-c", "exit 1", "odd.sh"}, "", "curly quote"},
		{[]string{"/bin/ls", "/no/such"}, "", "shellcheck"},
	} {
		out, code := b.whynot(side{}, append([]string{"cron", "--yes", "--"}, c.args...)...)
		if code != 3 || !strings.Contains(out, c.want) || (c.deny != "" && strings.Contains(out, c.deny)) {
			t.Errorf("%v: exit %d\n%s", c.args, code, out)
		}
	}
	// A script that works is left alone.
	b.write("ok.sh", "#!/bin/sh\ntrue “x”\n")
	if out, code := b.whynot(side{}, "cron", "--yes", "--", "./ok.sh"); code != 0 || strings.Contains(out, "curly") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestSystemScriptsAreLeftAlone(t *testing.T) {
	for path, want := range map[string]bool{"/usr/bin/which": true, "/bin/egrep": true, "/usr/local/bin/job": false, "/home/sam/usr/bin/job": false} {
		if got := partOfSystem(path); got != want {
			t.Errorf("%s: got %v", path, got)
		}
	}
}
