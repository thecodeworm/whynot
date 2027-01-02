package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// These errors name a script, but mean that the program on its #! line is
// missing: from Go, sh, bash 5.2 and newer, and older bash.
var cannotStart = regexp.MustCompile(`(?m)^(?:.*: )?(?:fork/exec ([\pL\pN_./+@ -]+): no such file or directory|([\pL\pN_./+@ -]+): (?:not found|cannot execute: required file not found|/[^:\n]+: bad interpreter: No such file or directory))$`)

// shebangClue says when a script is there, but the program on its first line is
// not. cwd is where relative paths start, or "" when that is not known.
func shebangClue(output, cwd string) string {
	for _, m := range cannotStart.FindAllStringSubmatch(here(output), 5) {
		name := m[1] + m[2]
		path := name
		if !filepath.IsAbs(path) {
			if cwd == "" {
				continue
			}
			path = filepath.Join(cwd, path)
		}
		program := shebangProgram(scriptText(path))
		if program == "" {
			continue
		}
		if _, err := os.Stat(program); os.IsNotExist(err) {
			return fmt.Sprintf("`%s` exists, but its first line runs `%s`, which does not exist here.", name, program)
		}
	}
	return ""
}

// shebangProgram is the full path of the program that a #! line starts, or ""
// when there is none. Windows line endings have their own clue.
func shebangProgram(text string) string {
	first, _, _ := strings.Cut(text, "\n")
	if !strings.HasPrefix(first, "#!") || strings.HasSuffix(first, "\r") {
		return ""
	}
	words := strings.Fields(first[2:])
	if len(words) == 0 || !filepath.IsAbs(words[0]) || !plainPath.MatchString(words[0]) {
		return ""
	}
	return words[0]
}
