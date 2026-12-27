package main

import (
	"strings"
	"testing"
)

// What a person copies has to hold the same value.
// Checked against cron on Debian 13 and cronie on Fedora 45.
// A script that reads its next result from a list, so that luck can be planned.
// The same setup is no reason to promise anything without a try.
func TestClueOnlyNamesPrograms(t *testing.T) {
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
	} {
		f := newFailing(Context{Argv: c.argv, Script: c.script, Cwd: b.dir, Env: map[string]string{"PATH": "/usr/bin:/bin"}}, 2)
		got := bashClue(c.output, f)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%v %q, %q: got %q", c.argv, c.script, c.output, got)
		}
	}
}
