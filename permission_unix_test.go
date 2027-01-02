//go:build unix

package main

import (
	"runtime"
	"strings"
	"testing"
)

func TestMacPrivacyClue(t *testing.T) {
	cases := map[string]string{
		"ls: /Users/alice/Documents: Operation not permitted":                          "Documents",
		"ls: /Users/alice/Desktop/notes.txt: Operation not permitted":                  "Desktop",
		"cat: /Users/alice/Downloads/a.txt: Operation not permitted":                   "Downloads",
		"zsh: operation not permitted: /Users/alice/Documents":                         "Documents",
		"PermissionError: [Errno 1] Operation not permitted: '/Users/alice/Documents'": "Documents",
		"Error: EPERM: operation not permitted, open '/Users/alice/Downloads/a.txt'":   "Downloads",
		"ls: /tmp/Documents: Operation not permitted":                                  "",
		"ls: /Users/alice/Documents2: Operation not permitted":                         "",
		"tool: script.sh: Operation not permitted":                                     "",
		"ls: /Users/alice/Documents: Permission denied":                                "",
	}
	for output, wantFolder := range cases {
		got := macPrivacyClue(output, "/tmp")
		if wantFolder == "" {
			if got != "" {
				t.Errorf("%q: got %q, want empty", output, got)
			}
			continue
		}
		for _, want := range []string{wantFolder, "System Settings", "Privacy & Security", "Full Disk Access", "every cron job", "moving the files"} {
			if !strings.Contains(got, want) {
				t.Errorf("%q: missing %q in %q", output, want, got)
			}
		}
	}
	got := permissionClue("ls: /Users/alice/Documents: Operation not permitted", "/", 1)
	if runtime.GOOS == "darwin" {
		if !strings.Contains(got, "Full Disk Access") {
			t.Errorf("darwin: got %q", got)
		}
	} else if got != "" {
		t.Errorf("non-darwin: got %q, want empty", got)
	}
}
