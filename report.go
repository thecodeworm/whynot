package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/term"
)

type printer struct {
	w     io.Writer
	color bool
}

func newPrinter(f *os.File) printer {
	return printer{f, term.IsTerminal(int(f.Fd())) && os.Getenv("NO_COLOR") == ""}
}

func (p printer) style(code, s string) string {
	if !p.color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}
func (p printer) bold(s string) string { return p.style("1", s) }
func (p printer) f(format string, a ...any) {
	fmt.Fprintf(p.w, format, a...)
}

// clean makes a value safe to print: recordings can come from other machines.
func clean(s string, limit int) string {
	r := []rune(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, s))
	if len(r) > limit {
		return string(r[:limit]) + "..."
	}
	return string(r)
}

// What a shell takes as the name of a variable.
var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var plainWord = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

func shellQuote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (f Factor) show(v *string) string {
	if v == nil {
		return "not set"
	}
	if f.Kind == "env" && (f.Hidden || *v == hiddenValue || isSecret(f.Name, *v)) {
		return "set (hidden)"
	}
	if *v == "" {
		return "empty"
	}
	if f.Kind == "cwd" {
		return clean(*v, 400) // both ends of a path matter
	}
	return clean(*v, 70)
}

// setup prints one place's settings, for the top of a CI log.
func (p printer) setup(s Snapshot) {
	c := s.Context
	limit := "unlimited"
	if c.NoFile > 0 {
		limit = fmt.Sprint(c.NoFile)
	}
	for _, r := range [][2]string{
		{"folder", c.Cwd}, {"machine", s.OS + "/" + s.Arch}, {"user", fmt.Sprintf("uid %d", s.UID)}, {"time zone", c.zone()},
		{"terminal", ttyText(c.TTY)}, {"umask", fmt.Sprintf("%03o", c.Umask)}, {"open files", limit},
	} {
		p.f("%-12s %s\n", r[0], clean(r[1], 400))
	}
	p.f("\n")
	names := append([]string(nil), s.Redacted...)
	for k := range c.Env {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if v, ok := c.Env[k]; ok {
			p.f("%s=%s\n", clean(k, 100), clean(v, 2000))
		} else {
			p.f("%s=(hidden)\n", clean(k, 100))
		}
	}
}

func pad(s string, n int) string {
	if l := len([]rune(s)); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}

func (p printer) list(heads [2]string, factors []Factor, untested, unchecked []string) {
	if len(factors)+len(untested) == 0 {
		p.f("No differences found.\n")
		return
	}
	p.f("%s %s %s\n", pad("", 24), p.bold(pad(heads[0], 34)), p.bold(heads[1]))
	for _, f := range factors {
		if f.Name == "PATH" && f.Good != nil && f.Bad != nil {
			g, b := strings.Split(*f.Good, ":"), strings.Split(*f.Bad, ":")
			p.f("%s %s %s\n", pad("PATH", 24), pad(fmt.Sprintf("%d folders", len(g)), 34), fmt.Sprintf("%d folders", len(b)))
			p.only(heads[0], g, b)
			p.only(heads[1], b, g)
			continue
		}
		p.f("%s %s %s\n", pad(clean(f.Name, 20), 24), pad(clean(f.show(f.Good), 30), 34), clean(f.show(f.Bad), 30))
	}
	p.untested(untested)
	p.unchecked(unchecked)
}

func (p printer) only(who string, a, b []string) {
	for _, d := range a {
		if !has(b, d) {
			p.f("  only in %s: %s\n", who, clean(d, 200))
		}
	}
}

func (p printer) unchecked(u []string) {
	if len(u) > 0 {
		p.f("\nThese hold hidden values, so whynot could not tell if they differ:\n  %s\n", clean(strings.Join(u, ", "), 300))
	}
}

func (p printer) untested(u []string) {
	if len(u) == 0 {
		return
	}
	p.f("\nDifferences whynot cannot test here:\n")
	for _, s := range u {
		p.f("  - %s\n", clean(s, 160))
	}
}

func lastLines(s string, n int) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, "  | "+clean(l, 150))
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return strings.Join(out, "\n")
}

func (p printer) cause(f Factor, lost string, place string, script bool) string {
	switch {
	case f.Name == "SHELL" && f.Kind == "env" && f.Good != nil && f.Bad != nil:
		what := "the command"
		if script {
			what = "the script has no #! line, so it"
		}
		return fmt.Sprintf("%s runs with %s where it fails, but %s where it works", what, f.show(f.Bad), f.show(f.Good))
	case f.Name == "PATH" && f.Kind == "env" && len(f.Add) > 0:
		dirs := clean(strings.Join(f.Add, " and "), 2000)
		s := "PATH is missing " + dirs
		if f.Front {
			s = "PATH needs " + dirs + " first, so a different version of a program gets used"
		} else if lost != "" {
			s += fmt.Sprintf(", so `%s` is not found", lost)
		}
		return s
	case f.Kind == "env" && f.Name == "PATH":
		return "PATH lists folders in a different order, so a different version of a program gets used"
	case f.Kind == "env" && f.Bad == nil:
		return f.Name + " is not set where it fails"
	case f.Kind == "env" && f.Good == nil:
		return fmt.Sprintf("%s is set where it fails (%s), but not where it works", f.Name, f.show(f.Bad))
	case f.Kind == "env":
		return fmt.Sprintf("%s is %s where it fails, but %s where it works", f.Name, f.show(f.Bad), f.show(f.Good))
	case f.Kind == "cwd":
		return fmt.Sprintf("it runs in %s instead of %s", f.show(f.Bad), f.show(f.Good))
	case f.Kind == "tty":
		if strings.HasPrefix(*f.Bad, "no") {
			return "there is no terminal where it fails, and the command needs one"
		}
		return fmt.Sprintf("the terminal is different (%s, but %s where it works)", *f.Bad, *f.Good)
	}
	return fmt.Sprintf("%s is %s where it fails, but %s where it works", f.Name, f.show(f.Bad), f.show(f.Good))
}

// fix suggests a change in the format the failing place uses.
func fix(f Factor, place string, fixed Context, lost string) string {
	if f.Name == "SHELL" && f.Good != nil {
		if path, ok := noShebang(fixed); ok {
			return fmt.Sprintf("make this the first line of %s:\n       #!%s", clean(path, 300), clean(*f.Good, 300))
		}
	}
	value := ""
	if f.Good != nil {
		value = *f.Good
	}
	if f.Name == "PATH" && f.Kind == "env" {
		value = fixed.Env["PATH"]
	}
	secret := f.Kind == "env" && (f.Hidden || value == hiddenValue || isSecret(f.Name, value))
	switch f.Kind {
	case "env":
		if secret {
			value = "<your value>"
		}
		shown := clean(value, 2000)
		note := ""
		if shown != value {
			note = "\n       (part of the value cannot be shown here, so copy it from where it works)"
		}
		value = shown
		if !shellName.MatchString(f.Name) {
			// The name can come from someone else, and a shell or crontab could
			// read it as a command.
			if f.Good == nil {
				// Some versions of env read such a name as an option, even quoted,
				// so there is no line that is safe to paste.
				if strings.HasPrefix(f.Name, "-") {
					return "remove the variable " + shellQuote(f.Name) + " where the command starts"
				}
				return "run it like this:  env -u " + shellQuote(f.Name) + " your-command"
			}
			return "run it like this:  env -- " + shellQuote(f.Name+"="+value) + " your-command" + note
		}
		if f.Good == nil {
			return "unset " + f.Name + "   (before the command)"
		}
		return envFix(f, place, value, lost, secret) + note
	case "cwd":
		s := "cd " + shellQuote(clean(value, 2000)) + " && ...   (before the command)"
		if p, err := resolve(fixed); err == nil && fixed.Script == "" && filepath.Dir(p) == value {
			s += "\n       or, at the top of a shell script:  cd \"$(dirname \"$0\")\""
		}
		return s
	case "umask":
		return "umask " + value + "   (before the command)"
	case "nofile":
		return "ulimit -n " + value + "   (before the command)"
	case "tty":
		return "tell the command not to ask, often with --yes, -y or --non-interactive\n       for a simple yes/no question:  yes | your-command"
	case "command":
		return "use the same command: " + clean(value, 200)
	}
	return ""
}

// envFix says how to set a variable where the command fails.
func envFix(f Factor, place, value, lost string, secret bool) string {
	switch place {
	case "cron":
		return fmt.Sprintf("add this line at the top of your crontab:\n       %s=%s", f.Name, value)
	case "ssh":
		if !secret {
			value = shellQuote(value)
		}
		return fmt.Sprintf("add this line near the top of the script, since .bashrc and .zshrc do not load:\n       export %s=%s", f.Name, value)
	case "github", "clean-ci":
		if place == "clean-ci" && len(f.Add) > 0 {
			what := "the program it needs"
			if lost != "" {
				what = "`" + lost + "`"
			}
			s := "install " + what + " in an earlier step"
			if a := setupAction[lost]; a != "" {
				s += ", for example with " + a
			}
			return s + "\n       (skip this if your CI machine already has it)"
		}
		if len(f.Add) > 0 && f.Name == "PATH" {
			var l []string
			for _, d := range f.Add {
				l = append(l, fmt.Sprintf(`echo %s >> "$GITHUB_PATH"`, shellQuote(clean(d, 2000))))
			}
			return "add a step before this one:\n       " + strings.Join(l, "\n       ")
		}
		if secret {
			return fmt.Sprintf("add it to the step's env:\n       %s: ${{ secrets.%s }}", f.Name, f.Name)
		}
		return fmt.Sprintf("add it to the step's env:\n       %s: %q", f.Name, value)
	case "systemd":
		// systemd reads a single % as the start of a specifier.
		return fmt.Sprintf("add to [Service]:\n       Environment=%q", strings.ReplaceAll(f.Name+"="+value, "%", "%%"))
	}
	if secret {
		return "export " + f.Name + "=<your value>"
	}
	return "export " + f.Name + "=" + shellQuote(value)
}

func (p printer) report(r Report, recordedExit int, recordedErr string) {
	switch r.Status {
	case "found":
		lost := lostProgram(r.Failure.Output, r.Fixed)
		_, script := noShebang(r.Fixed)
		word, verb := "causes", "it"
		if len(r.Causes) > 1 {
			word, verb = "together cause", "all of them"
		}
		p.f("%d differences found. %s\n\n", r.Total, p.bold(fmt.Sprintf("%d %s the failure:", len(r.Causes), word)))
		for _, f := range r.Causes {
			p.f("  %s %s\n", p.style("31", "x"), p.bold(p.cause(f, lost, r.BadPlace, script)))
		}
		if t := lastLines(r.Failure.Output, 3); t != "" {
			p.f("\nThe error it gives (exit %d):\n%s\n", r.Failure.Code, t)
		} else if r.Failure.TimedOut {
			p.f("\nIt hangs and never finishes.\n")
		}
		for i, n := range r.Notes {
			if i == 0 {
				p.f("\n")
			}
			p.f("%s %s\n", p.style("33", "Why:"), clean(n, 300))
		}
		p.f("\n%s fixed %s and nothing else, and the command passed (%d test runs)\n", p.style("32", "Proof:"), verb, r.Runs)
		if recordedExit != 0 && !r.Failure.TimedOut && r.Failure.Code != recordedExit {
			p.f("Note:  the recorded failure was exit %d, but it was exit %d here, so this may be a different failure.\n", recordedExit, r.Failure.Code)
		}
		p.f("\n%s\n", p.style("36", "Fix:"))
		for _, f := range r.Causes {
			p.f("     - %s\n", fix(f, r.BadPlace, r.Fixed, lost))
		}
		return
	case "needs-input":
		p.f("%s\n\n  %s\n\n", p.bold("The command stops to ask a question:"), clean(lastPrompt(r.Failure.Output), 200))
		if sudoPrompt.MatchString(lastPrompt(r.Failure.Output)) {
			p.f("Nobody can type a password in cron or CI. %s\n", sudoFix)
			return
		}
		p.f("Nobody can answer that in cron or CI. If the command has an option like --yes, -y or\n--non-interactive, use it there.\n\n")
		p.f("To check for other problems too, give whynot the answer:  --input y\n")
		return
	case "same":
		if recordedExit == 0 {
			p.f("%s there too: that setup is the same as this one.\n", p.style("32", "It should work"))
			break
		}
		p.f("Nothing whynot can test is different between the two runs.\n")
	case "good-fails":
		if r.Failure.TimedOut {
			p.f("The command did not finish in time here, so there is nothing to compare against.\n")
			p.f("If it is just slow, use a longer --timeout.\n")
		} else {
			p.f("The command fails here too, so there is nothing to compare against.\n")
			p.f("Get it working here first.\n")
		}
		if r.Detail != "" {
			p.f("  %s\n", clean(r.Detail, 200))
		}
		if t := lastLines(r.Failure.Output, 5); t != "" {
			p.f("\n%s\n", t)
		}
	case "bad-passes":
		if recordedExit == 0 {
			p.f("%s there too (%d test runs).\n", p.style("32", "It works"), r.Runs)
			if r.BadPlace == "clean-ci" {
				p.f("A real CI machine can still differ in its system and program versions.\n")
			}
			return
		} else {
			p.f("Not explained. With the failing run's setup recreated here, the command still passes.\n")
			p.f("So the cause is something else, like a file, the time, the network, or the machine.\n")
		}
	case "bad-unusable":
		p.f("Not explained. The failing setup could not be recreated: %s\n", clean(r.Detail, 200))
	case "flaky":
		p.f("Not explained. The same setup gave different results, so this command passes and fails at random\nor changes something each time it runs.\n")
	case "limit":
		p.f("Not explained within %d runs. Try a higher --max-runs.\n", r.Runs)
	case "stopped":
		p.f("Stopped after %d runs.\n", r.Runs)
	}
	c := ""
	if f := newFailing(r.Failed, r.Failure.Code); r.Status == "bad-passes" { // it only failed when it was recorded
		f.code = recordedExit
		if c = textClue(recordedErr, f); c == "" {
			c = clue(recordedErr, f)
		}
	} else if c = textClue(r.Failure.Output, f); c == "" {
		if c = fileClue(r.Failure.Output, f); c == "" && r.Status != "good-fails" {
			c = clue(r.Failure.Output, f)
		}
	}
	if c != "" {
		p.f("\nA clue, not proven: %s\n", c)
	}
	for i, s := range r.Odd {
		if i == 0 {
			p.f("\nNot proven, but look at this:\n")
		}
		p.f("  %s\n", clean(s, 300))
	}
	if r.Script != "" {
		p.f("\nTo find common mistakes in the script:  shellcheck %s\n", clean(shellQuote(r.Script), 300))
	}
	p.untested(r.Untested)
	p.unchecked(r.Unchecked)
}
