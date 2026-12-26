package main

import "testing"

func TestLostProgram(t *testing.T) {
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
	} {
		if got := lostProgram(output, fixed); got != "fake_dump" {
			t.Errorf("%q: got %q, want fake_dump", output, got)
		}
	}
	if got := lostProgram("fish: Unknown command: fakemissing", fixed); got != "" {
		t.Errorf("program missing in both setups: got %q", got)
	}
}
