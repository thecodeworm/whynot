package main

import (
	"os"
	"strings"
	"testing"
)

// How macOS, Debian, Alpine, Python, Node and zsh word it.
func TestMissingClue(t *testing.T) {
	needsUnix(t, "links that anyone may make")
	b := newBox(t)
	b.write("real/file", "")
	for link, to := range map[string]string{"dead": "/no/such/target", "odd": "/no/`x`", "good": "real", "deaddir": "gone"} {
		if err := os.Symlink(to, b.dir+"/"+link); err != nil {
			t.Fatal(err)
		}
	}
	for output, want := range map[string]string{
		"sh: 1: cannot create logs/out.txt: Directory nonexistent":                  "no folder `logs` where the command started. If the command should fill it, create it first: `mkdir -p 'logs'`",
		"sh: line 0: can't create logs/out.txt: nonexistent directory":              "no folder `logs`",
		"sh: logs/out.txt: No such file or directory":                               "no folder `logs`",
		"cp: cannot create regular file 'logs/x/y': No such file or directory":      "mkdir -p 'logs/x'",
		"FileNotFoundError: [Errno 2] No such file or directory: 'my logs/out.txt'": "`my logs`",
		"Error: ENOENT: no such file or directory, open 'logs/x'":                   "`logs`",
		"zsh: no such file or directory: logs/x":                                    "`logs`",
		"cat: /no-such-folder/x/y: No such file or directory":                       "the folder `/no-such-folder` does not exist here",
		"cat: real/none/x: No such file or directory":                               "`real/none`",
		"cat: dead: No such file or directory":                                      "`dead` is a link to `/no/such/target`, which does not exist here. A link with a full path",
		"cat: deaddir/x: No such file or directory":                                 "`deaddir` is a link to `gone`, which",
		"cat: odd: No such file or directory":                                       "`odd` is a link to something",
		"cat: config.txt: No such file or directory":                                "",
		"cat: real/x: No such file or directory":                                    "",
		"cat: good/file: No such file or directory":                                 "",
		"cat: real/file: No such file or directory":                                 "", // it is there after all
		"cat: real/file/x: No such file or directory":                               "",
		"cat: lo`gs/x: Permission denied":                                           "",
		"main.c:1:10: fatal error: openssl/ssl.h: No such file or directory":        "", // a header, not a folder to make
		"scp: backups/x: No such file or directory":                                 "", // on the other machine
		"./job.sh: line 2: my logs/out.txt: No such file or directory":              "`my logs`",
		"./job.sh: line 2: cd: my logs/x: No such file or directory":                "`my logs`",
		"sh: 1: cannot create my logs/out.txt: Directory nonexistent":               "mkdir -p 'my logs'",
		"tool: failed to open logs/x: No such file or directory":                    "`logs`",
		"tool: something about my logs/x: No such file or directory":                "", // where does the path start?
		"tar: logs/x.tar: Cannot open: No such file or directory":                   "`logs`",
	} {
		if got := missingClue(output, b.dir); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

// After a cd, a relative path starts somewhere else.
func TestPathsAfterCd(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("data/x", "")
	b.write("job.sh", "#!/bin/sh\ncd data\necho x > logs/out.txt\n")
	if out, code := b.whynot(side{}, "cron", "--yes", "--", "./job.sh"); code != 3 || strings.Contains(out, "clue") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, _ := b.whynot(side{}, "cron", "--yes", "-c", "cd data; cat /no-such-folder/x"); !strings.Contains(out, "the folder `/no-such-folder` does not exist") {
		t.Error(out)
	}
	if got := missingClue("cat: logs/x: No such file or directory", ""); got != "" {
		t.Error(got)
	}
}

func TestMissingClueIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\necho x > logs/out.txt\n")
	out, code := b.whynot(side{}, "cron", "--yes", "--", "./job.sh")
	if code != 3 || !strings.Contains(out, "A clue, not proven: there is no folder `logs`") {
		t.Errorf("exit %d\n%s", code, out)
	}
	b.write("log.txt", "sh: 1: cannot create logs/out.txt: Directory nonexistent\n")
	if out, _ = b.whynot(side{}, "summary", "log.txt"); !strings.Contains(out, "**A clue, not proven:** there is no folder `logs`") {
		t.Error(out)
	}
}
