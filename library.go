package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Only plain characters count in a name, so it can be repeated in Markdown.
var (
	missingLibrary = regexp.MustCompile(`error while loading shared libraries: ([\w./+@-]+): cannot open shared object file: No such file or directory`)
	missingDylib   = regexp.MustCompile(`(?m)\bdyld(?:\[\d+\])?: Library not loaded: ([\w./+@-]+)\s*$`)
	// GLIBCXX and other libraries have versions too, but those say nothing about
	// the age of the system.
	newerGlibc = regexp.MustCompile("version [`'‘]GLIBC_([0-9.]+)['’] not found")
)

// libraryClue explains a program that is there but cannot start, because a
// library that it needs is missing or too old.
func libraryClue(output string) string {
	if m := missingLibrary.FindStringSubmatch(output); m != nil && !isSecret("", m[1]) {
		return fmt.Sprintf("the library `%s` is not installed here. The program itself was found. ", m[1]) +
			"It can also be that the library is in a folder that only `LD_LIBRARY_PATH` in your terminal names."
	}
	// dyld says the same about a library that is there but for another processor.
	if m := missingDylib.FindStringSubmatch(output); m != nil && !isSecret("", m[1]) && !strings.Contains(output, "incompatible architecture") {
		return fmt.Sprintf("the library `%s` is not installed here. The program itself was found. ", m[1]) +
			"A Homebrew update can cause this, and `brew reinstall` of the program often helps."
	}
	if m := newerGlibc.FindStringSubmatch(output); m != nil {
		return fmt.Sprintf("the program, or a library it uses, was built for a newer Linux than this one: it needs glibc %s. ", m[1]) +
			"Use a build for this system, or run it on a newer one."
	}
	return ""
}
