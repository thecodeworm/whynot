package main

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
)

var windowsEnding = regexp.MustCompile(`\^M: bad interpreter|\$'[^'\n]*\\r'|\\r['’]: No such file|\r: (?:command )?not found|\r: bad interpreter`)

// windowsClue spots the errors that Windows line endings cause.
func windowsClue(output string) string {
	if windowsEnding.MatchString(output) {
		return "a script has Windows line endings (CRLF), and the extra character at the end of each line breaks it. Save it with LF line endings."
	}
	return ""
}

var shells = []string{"sh", "bash", "dash", "zsh", "ksh", "ash"}

// checkScript finds the shell script a command runs, and the characters in it
// that look normal but are not. Copying from a web page or a chat adds them.
func checkScript(c Context) (path string, odd []string) {
	if c.Script != "" {
		return "", oddCharacters("the code", c.Script)
	}
	if len(c.Argv) == 0 {
		return "", nil
	}
	p, err := resolve(c)
	if err != nil {
		return "", nil
	}
	if has(shells, filepath.Base(p)) { // sh job.sh
		if len(c.Argv) < 2 || strings.HasPrefix(c.Argv[1], "-") {
			return "", nil
		}
		if p = c.Argv[1]; !filepath.IsAbs(p) {
			p = filepath.Join(c.Cwd, p)
		}
	}
	f, err := openRegular(p)
	if err != nil {
		return "", nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return "", nil
	}
	text := string(b)
	first, _, _ := strings.Cut(text, "\n")
	first = strings.TrimPrefix(first, "\ufeff")
	name := filepath.Base(p)
	if strings.HasPrefix(first, "#!") {
		// The program that runs it is the last word, except for options.
		words := strings.Fields(first[2:])
		for len(words) > 1 && strings.HasPrefix(words[len(words)-1], "-") {
			words = words[:len(words)-1]
		}
		if len(words) == 0 || !has(shells, filepath.Base(words[len(words)-1])) {
			// Other languages report odd characters well, except on this line.
			return "", oddCharacters(name, first)
		}
	}
	return p, oddCharacters(name, text)
}

var (
	quoted   = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	comment  = regexp.MustCompile(`(^|\s)#.*`)
	longDash = regexp.MustCompile(`(^|\s)[–—]+\w`)
)

// oddCharacters names the first line that has each kind.
func oddCharacters(name, text string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(line int, what string) {
		if !seen[what] {
			seen[what] = true
			out = append(out, fmt.Sprintf("%s line %d %s", name, line, what))
		}
	}
	for i, l := range strings.Split(text, "\n") {
		if i == 0 && strings.HasPrefix(l, "\ufeff") {
			add(1, "starts with an invisible mark, so the #! line does not work. Save the file as UTF-8 without BOM.")
			l = strings.TrimPrefix(l, "\ufeff")
		}
		if strings.HasSuffix(l, "\r") {
			add(i+1, "ends like a Windows file (CRLF). Save the file with LF line endings.")
		}
		// These are fine in text and comments, so only look at the rest.
		l = comment.ReplaceAllString(quoted.ReplaceAllString(l, ""), "")
		if strings.ContainsAny(l, "\u00a0\u2007\u202f") {
			add(i+1, "has a non-breaking space. It looks like a space, but the shell does not split words there. Type a normal one.")
		}
		if strings.ContainsAny(l, "\u200b\u200c\u200d\u2060\ufeff\u00ad") {
			add(i+1, "has an invisible character. Delete the line and type it again.")
		}
		if strings.ContainsAny(l, "“”‘’") {
			add(i+1, "has a curly quote, which the shell does not treat as a quote. Use \" or '.")
		}
		if longDash.MatchString(l) {
			add(i+1, "has a long dash where an option starts. Use - instead.")
		}
	}
	return out
}
