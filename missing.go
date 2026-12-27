package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const quotedPath = `['‘]([\pL\pN_./+@ -]+)['’]`

// How programs name a path that is not there. Only plain characters count, so
// the path can be repeated in Markdown.
var missingPath = []*regexp.Regexp{
	regexp.MustCompile(quotedPath + `: No such file or directory`),
	regexp.MustCompile(`(?:No such file or directory: |ENOENT: no such file or directory, \w+ )'([\pL\pN_./+@ -]+)'`),
	regexp.MustCompile(`(?m)no such file or directory: ([\pL\pN_./+@ -]+)$`), // zsh
}

var missingLast = regexp.MustCompile(`^(.+?): (?:No such file or directory|Directory nonexistent|nonexistent directory)`)

var (
	// Paths on another machine, and headers that a compiler looks for in many
	// folders. Nothing here can say more about those.
	notHere = regexp.MustCompile(`\bfatal error: |(?:^|\s)(?:scp|sftp|remote): `)
	// A shell names the path as it is, so it can have spaces in it.
	shellLine = regexp.MustCompile(`(?:^|: )line \d+: (?:[\w-]+: )?$`)
	shellVerb = regexp.MustCompile(`^(?:cannot|can't) (?:create|open|access|stat|cd to) (.+)$`)
	// In other text only the last word can be a path.
	otherVerb = regexp.MustCompile(`(?i)^(?:(?:error|failed|failure|unable|cannot|can't|could not|couldn't|rename)\b(?:.* )?)?(?:open|opening|create|creating|read|reading|write|writing|access|stat|load|loading|file|directory|to) (\S+)$`)
)

// here leaves out the lines that are about somewhere else.
func here(output string) string {
	lines := strings.Split(output, "\n")
	return strings.Join(slices.DeleteFunc(lines, notHere.MatchString), "\n")
}

// pathAtEnd finds the path that comes right before an error, as in
// "job.sh: line 2: my logs/out.txt: No such file". before is what comes first.
// It returns "" when it is not clear where the path starts.
func pathAtEnd(text string) (before, path string) {
	text = strings.TrimSpace(text)
	i := strings.LastIndex(text, ": ")
	last := text
	if i >= 0 {
		before, last = text[:i+2], text[i+2:]
	}
	if last == "Cannot open" || last == "Cannot stat" { // tar
		return pathAtEnd(strings.TrimSuffix(before, ": "))
	}
	whole := shellLine.MatchString(before)
	if m := otherVerb.FindStringSubmatch(last); m != nil && !whole {
		before, last = before+strings.TrimSuffix(last, m[1]), m[1]
	} else if m := shellVerb.FindStringSubmatch(last); m != nil {
		before, last, whole = before+strings.TrimSuffix(last, m[1]), m[1], true
	}
	if !plainPath.MatchString(last) || (strings.Contains(last, " ") && !whole) {
		return before, ""
	}
	return before, last
}

var plainPath = regexp.MustCompile(`^[\pL\pN_./+@ -]+$`)

// missingClue looks up the paths an error names, and says which folder is not
// there or which link leads nowhere. A missing file alone gives no clue,
// because the error already says that.
//
// cwd is where relative paths start, or "" when that is not known.
func missingClue(output, cwd string) string {
	output = here(output)
	for _, l := range strings.Split(output, "\n") {
		if m := missingLast.FindStringSubmatch(l); m != nil {
			if _, path := pathAtEnd(m[1]); path != "" {
				if c := whatIsMissing(path, cwd); c != "" {
					return c
				}
			}
		}
	}
	for _, re := range missingPath {
		for _, m := range re.FindAllStringSubmatch(output, 5) {
			if c := whatIsMissing(m[1], cwd); c != "" {
				return c
			}
		}
	}
	return ""
}

func whatIsMissing(name, cwd string) string {
	if cwd == "" && !filepath.IsAbs(name) {
		return ""
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		short := strings.Join(parts[:i+1], "/")
		if short == "" || parts[i] == "" {
			continue
		}
		p := short
		if !filepath.IsAbs(p) {
			p = cwd + "/" + p // not Join, which would undo link/..
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			if err != nil {
				return ""
			}
			continue
		}
		if to, err := os.Readlink(p); err == nil {
			if !plainPath.MatchString(to) {
				return fmt.Sprintf("`%s` is a link to something that does not exist here.", short)
			}
			s := fmt.Sprintf("`%s` is a link to `%s`, which does not exist here.", short, to)
			if filepath.IsAbs(to) {
				s += " A link with a full path breaks when it is copied to another machine or into a container."
			}
			return s
		}
		if i == len(parts)-1 {
			return ""
		}
		folder := strings.Join(parts[:len(parts)-1], "/")
		if filepath.IsAbs(name) {
			return fmt.Sprintf("the folder `%s` does not exist here. If the command should fill it, create it first: `mkdir -p '%s'`", short, folder)
		}
		s := fmt.Sprintf("there is no folder `%s` where the command started.", short)
		return s + fmt.Sprintf(" If the command should fill it, create it first: `mkdir -p '%s'`. Git does not save empty folders.", folder)
	}
	return ""
}
