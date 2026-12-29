package main

import (
	"regexp"
	"runtime"
)

var execFormatError = regexp.MustCompile(`(?i)\b(?:exec format error|bad CPU type in executable)\b`)

// processorClue suggests a mismatch without assuming the program is intact.
func processorClue(output string) string {
	if !execFormatError.MatchString(output) {
		return ""
	}
	return "the program may be damaged or built for another processor or operating system. " +
		"This machine is " + runtime.GOOS + "/" + runtime.GOARCH + ". " +
		"For example, `file ./tool` shows what `./tool` was built for."
}
