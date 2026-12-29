package main

import (
	"runtime"
	"strings"
	"testing"
)

func TestProcessorClue(t *testing.T) {
	wants := []string{
		"may be damaged", "processor", "operating system",
		runtime.GOOS + "/" + runtime.GOARCH, "file ./tool",
	}
	for _, output := range []string{
		"job.sh: line 2: ./tool: cannot execute binary file: Exec format error",
		"sh: 1: ./tool: Exec format error",
		"exec /app/tool: exec format error",
		"zsh: bad CPU type in executable: ./tool",
	} {
		got := errorClue(output)
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%q: got %q, want it to mention %q", output, got, want)
				break
			}
		}
	}
	if got := errorClue("cat: ./tool: No such file or directory"); got != "" {
		t.Errorf("missing file: got %q, want no clue", got)
	}
}
