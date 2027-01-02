package main

import (
	"strings"
	"testing"
)

// Mostly real messages from macOS, Debian 13, Ubuntu 26.04 and Alpine.
func TestOptionClue(t *testing.T) {
	for output, want := range map[string]string{
		"date: illegal option -- d\nusage: date [-jnRu]":                                                                                  "`date` does not know an option it was given. Mac and Linux",
		"date: invalid option -- 'v'\nTry 'date --help' for more information.":                                                            "Mac and Linux",
		"error: unexpected argument '--bogus' found\n\n  tip: to pass it, use '-- --bogus'\n\nUsage: /usr/bin/ls [OPTION]... [FILE]...\n": "`ls` does not know an option it was given. Mac and Linux",
		"error: unexpected argument 'x' found\n\nUsage: faketool\n":                                                                       "",
		"ls: unrecognized option `--bogus'":                                                                                               "`ls`",
		"/x/job.sh: line 3: stat: illegal option -- c":                                                                                    "`stat`",
		"bash: line 1: set: -Q: invalid option":                                                                                           "`set`",
		"grep: unrecognized option: Y\nBusyBox v1.38.0 (2026-12-01) multi-call":                                                           "BusyBox",
		"faketool: error: unknown option --x":                                                                                             "`faketool` does not know an option it was given. Check",
		"sed: can't read s/a/b/: No such file or directory":                                                                               "sed -i.bak",
		"sed: s/a/b/: No such file or directory":                                                                                          "sed -i.bak",
		"sed: 1: \"f.txt\n\": invalid command code f":                                                                                     "sed -i.bak",
		"sed: can't read notes.txt: No such file or directory":                                                                            "",
		"error: unknown option '--x'":                                                                                                     "the error does not say which program",
		"error: unknown option `x'\nusage: git log\ngrep: invalid option -- 'Y'":                                                          "`grep` does not know",
		"sh: read: line 0: illegal option -s":                                                                                             "`read`",
		"the user chose an unknown option":                                                                                                "",
		"cat: x: No such file or directory":                                                                                               "",
		"chmod: illegal option -- -":                                                                                                      "Mac and Linux",
		"chown: illegal option -- -":                                                                                                      "Mac and Linux",
		"mkdir: illegal option -- -":                                                                                                      "Mac and Linux",
		"comm: illegal option -- -":                                                                                                       "Mac and Linux",
		"od: illegal option -- w":                                                                                                         "Mac and Linux",
		"paste: illegal option -- z":                                                                                                      "Mac and Linux",
		"basename: illegal option -- z":                                                                                                   "Mac and Linux",
		"hostname: illegal option -- I":                                                                                                   "Mac and Linux",
		"uptime: illegal option -- p":                                                                                                     "Mac and Linux",
		"script: illegal option -- c":                                                                                                     "Mac and Linux",
		"faketool: illegal option -- w":                                                                                                   "Check the spelling",
	} {
		if got := optionClue(output); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

func TestOptionClueIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	out, code := b.whynot(side{}, "cron", "--yes", "--", "ls", "--bogus-option")
	if code != 3 || !strings.Contains(out, "A clue, not proven: `ls` does not know") {
		t.Errorf("exit %d\n%s", code, out)
	}
	b.write("log.txt", "ls: unrecognized option '--bogus'\n")
	if out, _ = b.whynot(side{}, "summary", "log.txt"); !strings.Contains(out, "**A clue, not proven:** `ls` does not know") {
		t.Error(out)
	}
}
