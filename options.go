package main

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	badOption = regexp.MustCompile(`(?m)([\w.+-]+): (?:line \d+: )?(?:error: )?(?:-[\w-]+: )?(?:illegal|invalid|unrecognized|unknown|bad) option\b`)
	// "error: unknown option" is all that git and npm say, and a shell gives a line.
	notAName = regexp.MustCompile(`(?i)^(?:error|err|fatal|warning|usage|failed|failure|exception|line|\d+)$`)
	// Programs written in Rust, which includes ls, date and others on new Ubuntu.
	badArgument = regexp.MustCompile(`error: unexpected argument '-[^'\n]*' found(?:.*\n)+?Usage: (?:\S*/)?([\w.+-]+)`)
	// What sed -i does with the other system's way of writing it.
	macSedOnLinux = regexp.MustCompile(`sed: (?:can't read )?(?:s|y)([/|#,@!]).*: No such file or directory`)
	linuxSedOnMac = regexp.MustCompile(`sed: 1: "[^"]*": (?:invalid command code|extra characters at the end of|command \w expects|undefined label|unterminated)`)
)

// Programs that Macs have from BSD and Linux has from GNU.
var twoKinds = strings.Fields("awk base64 basename chmod chown comm cp cut date df du find grep head hostname id install join ln ls mkdir mktemp mv od paste ps " +
	"readlink realpath rm script sed seq sort split stat tail tar tee touch tr uniq uptime wc xargs")

// optionClue explains options that work on one machine and not on another.
func optionClue(output string) string {
	if macSedOnLinux.MatchString(output) || linuxSedOnMac.MatchString(output) {
		return "`sed -i` is written differently: `sed -i '' 's/a/b/'` on a Mac, and `sed -i 's/a/b/'` on Linux. `sed -i.bak 's/a/b/'` works on both."
	}
	all := append(badOption.FindAllStringSubmatch(output, -1), badArgument.FindAllStringSubmatch(output, -1)...)
	if len(all) == 0 {
		return ""
	}
	m := all[0]
	for _, x := range all {
		if !notAName.MatchString(x[1]) {
			m = x
			break
		}
	}
	s := fmt.Sprintf("`%s` does not know an option it was given.", m[1])
	if notAName.MatchString(m[1]) {
		s = "a program does not know an option it was given, but the error does not say which program."
	}
	switch {
	case strings.Contains(output, "BusyBox v"):
		return s + " This is the small BusyBox version, as on Alpine, which has fewer options. Installing the full program there should help."
	case has(twoKinds, m[1]):
		return s + " Mac and Linux have different versions of it, with different options, and the same letter can mean different things."
	}
	return s + " Check the spelling, and compare its version in both places."
}
