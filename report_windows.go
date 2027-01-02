package main

// What report.go needs from Windows: lines to copy that work in PowerShell and
// in cmd.

import (
	"os"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

var (
	// Neither shell reads anything special in these.
	windowsWord = regexp.MustCompile(`^[\w+=:./\\-]+$`)
	// PowerShell takes a curly quote for a straight one.
	singleQuote = regexp.MustCompile(`['‘’‚‛]`)
)

// shellQuote writes a text for both shells. They only agree on double quotes,
// and on what is in them if there is nothing that one of the two replaces.
func shellQuote(s string) string {
	switch {
	case windowsWord.MatchString(s):
		return s
	case !strings.ContainsAny(s, "\"“”„$`%"):
		return `"` + s + `"`
	}
	return powerShellQuote(s)
}

// powerShellQuote is for a text that PowerShell has to take as it is.
func powerShellQuote(s string) string {
	return "'" + singleQuote.ReplaceAllString(s, "$0$0") + "'"
}

// systemFix suggests a change for PowerShell, and for cmd if that can write it.
// It returns "" when the answer in fix is right on Windows too.
func systemFix(f Factor, place, value string) string {
	both := func(powerShell, cmd, value string) string {
		if strings.ContainsAny(value, `%"`) {
			return powerShell + "   (in PowerShell, before the command)"
		}
		return powerShell + "   (before the command)\n       or in cmd:  " + cmd
	}
	quoted, note := powerShellQuote(value), ""
	switch {
	case f.Kind == "env" && (f.Hidden || value == hiddenValue || isSecret(f.Name, value)):
		value, quoted = "<your value>", "<your value>"
	case len(value) > longestCopy:
		value, quoted, note = missing, missing, tooLong
	case !printable(value):
		value, quoted, note = missing, missing, "\n       (it has characters in it that whynot does not show)"
	case value == "":
		note = "\n       (cmd, and PowerShell before 7.5, take away a variable that is set to nothing)"
	}
	if f.Kind == "cwd" {
		return both("cd "+quoted, `cd /d "`+value+`"`, value) + note
	}
	if f.Kind != "env" || sharedFunction.MatchString(f.Name) {
		return ""
	}
	if !shellName.MatchString(f.Name) { // such as ProgramFiles(x86), or something odd from someone else
		if f.Good == nil {
			return "remove the variable " + powerShellQuote(f.Name) + " before the command"
		}
		return "set the variable " + powerShellQuote(f.Name) + " before the command, to:  " + quoted + note
	}
	dirs := joinPath(f.Add)
	switch {
	case f.Good == nil:
		// Remove-Item does not always find a variable that is set to nothing.
		return both("$env:"+f.Name+" = $null", `set "`+f.Name+`="`, "")
	case place == "github" && dirs != "" && printable(dirs):
		lines := make([]string, len(f.Add))
		for i, d := range f.Add {
			lines[i] = "\n       echo " + powerShellQuote(d) + " >> $env:GITHUB_PATH"
		}
		return "add a step before this one:" + strings.Join(lines, "")
	case place == "github":
		return ""
	case dirs != "" && printable(dirs) && f.Front:
		return both("$env:PATH = "+powerShellQuote(dirs+";")+" + $env:PATH", `set "PATH=`+dirs+`;%PATH%"`, dirs)
	case dirs != "" && printable(dirs):
		return both("$env:PATH += "+powerShellQuote(";"+dirs), `set "PATH=%PATH%;`+dirs+`"`, dirs)
	case value == "":
		return "$env:" + f.Name + " = ''   (in PowerShell 7.5 or newer, before the command)" + note
	}
	return both("$env:"+f.Name+" = "+quoted, `set "`+f.Name+"="+value+`"`, value) + note
}

// readsEscapes says if a terminal understands color codes. A console does so
// only after a program asks for it.
func readsEscapes(f *os.File) bool {
	var mode uint32
	console := windows.Handle(f.Fd())
	return windows.GetConsoleMode(console, &mode) == nil &&
		windows.SetConsoleMode(console, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
