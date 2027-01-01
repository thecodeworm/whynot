package main

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var windowsEnding = regexp.MustCompile(`\^M: bad interpreter|\$'[^'\n]*\\r'|\\r['’]: No such file|\benv: [^\s:]+\\r: No such file|\r: (?:command )?not found|\r: bad interpreter`)

// A name that ends in the extra character can also be read from a list.
var windowsName = regexp.MustCompile(`\$'[^'\n]*\\r': No such file`)

// windowsClue spots the errors that Windows line endings cause.
func windowsClue(output string) string {
	if windowsName.MatchString(output) {
		return "a script, or a file with names that it reads, has Windows line endings (CRLF), so there is an extra character at the end of a name. Save it with LF line endings."
	}
	if windowsEnding.MatchString(output) {
		return "a script has Windows line endings (CRLF), and the extra character at the end of each line breaks it. Save it with LF line endings."
	}
	return ""
}

var shells = []string{"sh", "bash", "dash", "zsh", "ksh", "ash"}

// unixShell says if a program is one of these. On Windows, it is called bash.exe.
func unixShell(path string) bool {
	name := filepath.Base(path)
	if runtime.GOOS == "windows" {
		name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	}
	return has(shells, name)
}

// scriptPath finds the script that a command runs, or "" when that is not clear.
// It can be a program too.
func scriptPath(c Context) string {
	if c.Script != "" || len(c.Argv) == 0 {
		return ""
	}
	p, err := resolve(c)
	if err != nil {
		return ""
	}
	if unixShell(p) { // sh job.sh
		if p = shellFile(c.Argv[1:]); p == "" {
			return ""
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.Cwd, p)
		}
	}
	return p
}

var plainOptions = regexp.MustCompile(`^[-+][abefhiklmnprtuvxBCEHPT]+$`)

// shellFile finds the script among a shell's arguments. It only knows options
// that do not change what comes next, and -o, which takes a value. After -c
// comes code, and with -s the script is read from the input.
func shellFile(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case plainOptions.MatchString(a):
		case len(a) > 1 && strings.HasSuffix(a, "o") && plainOptions.MatchString(a[:len(a)-1]+"e"): // -euo pipefail
			i++
		case strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+"):
			return ""
		default:
			return a
		}
	}
	return ""
}

// scriptText returns the text of a script, or "" when it is a program.
func scriptText(path string) string {
	f, err := openRegular(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return ""
	}
	return string(b)
}

// checkScript finds the shell script a command runs, and the characters in it
// that look normal but are not. Copying from a web page or a chat adds them.
func checkScript(c Context) (path string, odd []string) {
	if runtime.GOOS == "windows" && c.hasCommand() && !unixShell(c.argv()[0]) {
		return "", nil // cmd and PowerShell read these characters in another way
	}
	if c.Script != "" {
		return "", oddCharacters("the code", c.Script)
	}
	p := scriptPath(c)
	if p == "" || partOfSystem(p) {
		return "", nil
	}
	text := scriptText(p)
	if text == "" {
		return "", nil
	}
	first, _, _ := strings.Cut(text, "\n")
	first = strings.TrimPrefix(first, "\ufeff")
	name := filepath.Base(p)
	if strings.HasPrefix(first, "#!") {
		if !has(shells, interpreter(first)) {
			// Other languages report odd characters well, except on this line.
			return "", oddCharacters(name, first)
		}
	}
	return p, oddCharacters(name, text)
}

// partOfSystem says if a script came with the system, such as /usr/bin/which.
// Nobody wants to hear what is odd in those.
func partOfSystem(path string) bool {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if strings.HasPrefix(path, "/usr/local/") {
		return false
	}
	for _, d := range []string{"/bin/", "/sbin/", "/usr/", "/lib/", "/System/", "/Library/"} {
		if strings.HasPrefix(path, d) {
			return true
		}
	}
	return false
}

var (
	quoted   = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	comment  = regexp.MustCompile(`(^|\s)#.*`)
	longDash = regexp.MustCompile(`(^|\s)[–—]+\w`)
	heredoc  = regexp.MustCompile(`<<(-?)[ \t]*(?:'([^']+)'|"([^"]+)"|\\?([\w.!-]+))`)
)

// codeLines returns the lines of a shell script without the text in quotes, the
// comments and the <<END blocks, which can all go over several lines.
func codeLines(text string) []string {
	lines := strings.Split(text, "\n")
	out := make([]string, len(lines))
	var ends []string // of the <<END blocks that are still open
	var tabs []bool
	open := byte(0)
	for n, l := range lines {
		if open == 0 && len(ends) > 0 {
			end := strings.TrimSuffix(l, "\r")
			if tabs[0] {
				end = strings.TrimLeft(end, "\t")
			}
			if end == ends[0] {
				ends, tabs = ends[1:], tabs[1:]
			}
			continue
		}
		var code strings.Builder
	line:
		for i := 0; i < len(l); i++ {
			ch := l[i]
			switch {
			case open == '\'':
				if ch == '\'' {
					open = 0
				}
			case ch == '\\':
				i++
				if open == 0 && i < len(l) && l[i] >= 0x80 { // keep the character whole
					code.WriteByte(l[i])
				}
			case open == '"' || open == '$':
				if (open == '"' && ch == '"') || (open == '$' && ch == '\'') {
					open = 0
				}
			case ch == '\'' && i > 0 && l[i-1] == '$': // $'it\'s'
				open = '$'
			case ch == '"' || ch == '\'':
				open = ch
			case ch == '#' && (i == 0 || strings.IndexByte(" \t;&|(", l[i-1]) >= 0):
				break line
			case strings.HasPrefix(l[i:], "<<<"):
				code.WriteString("<<<")
				i += 2
			case strings.HasPrefix(l[i:], "<<"):
				if m := heredoc.FindStringSubmatch(l[i:]); m != nil && strings.HasPrefix(l[i:], m[0]) {
					ends, tabs = append(ends, m[2]+m[3]+m[4]), append(tabs, m[1] != "")
					i += len(m[0]) - 1
				} else {
					code.WriteString("<<")
					i++
				}
			default:
				code.WriteByte(ch)
			}
		}
		out[n] = code.String()
	}
	if open != 0 || len(ends) > 0 {
		// Something does not end. An odd character may be the reason, so look at
		// each line by itself.
		for n, l := range lines {
			out[n] = comment.ReplaceAllString(quoted.ReplaceAllString(l, ""), "")
		}
	}
	return out
}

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
	code := codeLines(strings.TrimPrefix(text, "\ufeff"))
	for i, l := range strings.Split(text, "\n") {
		if i == 0 && strings.HasPrefix(l, "\ufeff") {
			add(1, "starts with an invisible mark, so the #! line does not work. Save the file as UTF-8 without BOM.")
		}
		if strings.HasSuffix(l, "\r") {
			add(i+1, "ends like a Windows file (CRLF). Save the file with LF line endings.")
		}
		// These are fine in text and comments, so only look at the rest.
		l = code[i]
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
