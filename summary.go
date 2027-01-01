package main

// The Markdown report that the GitHub Action adds to a failed job. It runs
// nothing: it reads the command's output, and compares this setup with a saved
// one. The output can hold anything, so it only ever goes inside a code block.

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const (
	outputBytes = 64 * 1024 // how much of the end of the output is read
	outputLines = 20
	namesShown  = 20
	// GitHub masks a secret only when all of it is there, so a line or value
	// that is too long is left out, never cut short.
	longestLine  = 1000
	longestValue = 70
)

func cmdSummary(args []string) int {
	fs := newFlags("summary")
	setup := fs.String("setup", "", "")
	code := fs.Int("exit", 1, "")
	clueFile := fs.String("clue-file", "", "")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if fs.NArg() != 1 {
		return fail("give the file that holds the command's output")
	}
	output, err := readEnd(fs.Arg(0), outputBytes)
	if err != nil {
		return fail("%v", err)
	}
	here, err := capture(nil, "")
	if err != nil {
		return fail("%v", err)
	}
	var there *Snapshot
	setupBad := false
	if *setup != "" {
		if s, err := loadFile(*setup); err == nil {
			there = &s
		} else {
			setupBad = true
		}
	}
	report, clue := summary(*code, output, here, there, setupBad)
	if *clueFile != "" {
		if err := writePrivate(*clueFile, []byte(clue)); err != nil {
			return fail("%v", err)
		}
	}
	fmt.Print(report)
	return 0
}

func readEnd(path string, limit int64) (string, error) {
	f, err := openInput(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	cut := st.Size() > limit
	if cut {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return "", err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return "", err
	}
	if cut { // the first line is half a line, which could be half a secret
		_, b, _ = bytes.Cut(b, []byte("\n"))
	}
	return string(bytes.ToValidUTF8(b, []byte("?"))), nil
}

// summary returns the report and its clue. there is nil when no setup was saved.
func summary(code int, output string, here Snapshot, there *Snapshot, setupBad bool) (report, clue string) {
	lines := outputTail(output, here.Context.Env)
	text := strings.Join(lines, "\n")
	clue = summaryClue(code, text, here.Context)

	var b strings.Builder
	fmt.Fprintf(&b, "## whynot: the command failed (exit %d)\n\n", code)
	if clue != "" {
		fmt.Fprintf(&b, "**A clue, not proven:** %s\n\n", clue)
	} else {
		b.WriteString("whynot found no clue in the output.\n\n")
	}
	if len(lines) > 0 {
		b.WriteString("The end of the output:\n\n" + codeBlock(text) + "\n")
	}
	switch {
	case setupBad:
		b.WriteString("Could not read the setup file given in `setup`. Make one with `whynot env -o`.\n")
	case there == nil:
		b.WriteString("To see what differs here, run `whynot env -o works.json` where the command works, " +
			"commit the file, and add `setup: works.json`.\n")
	default:
		b.WriteString("### Different from where it works\n\n")
		if d := setupDiff(*there, here, text); d != "" {
			b.WriteString("None of these is proven to be the cause.\n\n" + codeBlock(d))
		} else {
			b.WriteString("whynot found no differences in what it compares.\n")
		}
	}
	return b.String() + "\n", clue
}

// outputTail returns the last lines of the output, safe to show again.
func outputTail(output string, env map[string]string) []string {
	output = strings.ReplaceAll(strings.ReplaceAll(output, "\r\n", "\n"), "\r", "\n")
	var out []string
	for _, l := range strings.Split(hideSecrets(output, env), "\n") {
		if len(l) > longestLine {
			l = "[a very long line is not shown]"
		}
		if strings.TrimSpace(l) != "" {
			out = append(out, clean(l, longestLine))
		}
	}
	if len(out) > outputLines {
		out = out[len(out)-outputLines:]
	}
	return out
}

// codeBlock fences text with more backticks than it contains, so it cannot
// end the block early.
func codeBlock(s string) string {
	longest, run := 2, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	return fence + "text\n" + strings.TrimRight(s, "\n") + "\n" + fence + "\n"
}

// killedClue explains exit codes 137 (SIGKILL) and 143 (SIGTERM).
// It is checked after other clues so a clearer error message takes priority.
func killedClue(code int, output string) string {
	switch code {
	case 137: // 128 + 9 = SIGKILL
		return "the command was killed (exit 137). This often means it ran out of memory, but it can also be another signal 9 source."
	case 143: // 128 + 15 = SIGTERM
		return "the command was terminated (exit 143). This often means it was cancelled or ran out of time."
	}
	return ""
}

// summaryClue finds the best clue in the output. The names it repeats from
// there are limited to letters, digits and _.+-
func summaryClue(code int, output string, c Context) string {
	f := newFailing(c, code) // the output is all there is: not which script ran
	if s := unsetClue(output, c.Env); s != "" {
		return s
	}
	if s := textClue(output, f); s != "" {
		return s
	}
	if s := fileClue(output, f); s != "" {
		if strings.Contains(s, "where the command started") {
			s += " If the command uses cd first, look for it there instead."
		}
		return s
	}
	if s := killedClue(code, output); s != "" {
		return s
	}
	name := missingProgram(output, code, c)
	if name == "" {
		return localeWarningClue(output)
	}
	s := fmt.Sprintf("`%s` was not found. It may not be installed on this runner, or its folder is not in PATH.", name)
	if a := setupAction[name]; a != "" {
		s += fmt.Sprintf(" `%s` can install it.", a)
	}
	return s
}

// Variables that always differ between a person's computer and a runner.
var expectedVars = regexp.MustCompile(`^(HOME|USER|LOGNAME|HOSTNAME|SHELL|PATH|CI|COLORTERM|LS_COLORS|LSCOLORS|(TERM|ITERM|SSH|XPC|__CF|LC_TERMINAL|GITHUB|RUNNER|WHYNOT)(_.*)?)$`)

// setupDiff lists what differs between a saved setup and this one. Values are
// only shown for variables that the output names.
func setupDiff(there, here Snapshot, output string) string {
	g, b := there.Context, here.Context
	var rows strings.Builder
	row := func(name, was, is, note string) {
		if rows.Len() == 0 {
			fmt.Fprintf(&rows, "%s %s %s\n", pad("", 20), pad("where it works", 28), "this run")
		}
		fmt.Fprintf(&rows, "%s %s %s%s\n", pad(clean(name, 40), 20), pad(clean(was, 70), 28), clean(is, 70), note)
	}

	secret := secretVars(g.Env, b.Env)
	names := map[string]bool{}
	for k := range g.Env {
		names[k] = true
	}
	for k := range b.Env {
		names[k] = true
	}
	for _, k := range there.Redacted {
		names[k] = true
	}
	sorted := make([]string, 0, len(names))
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	words := map[string]bool{}
	for _, w := range regexp.MustCompile(`\w+`).FindAllString(output, -1) {
		words[w] = true
	}
	var missing, empty, changed []string
	for _, k := range sorted {
		if k == "PATH" || k == "TZ" || noisyVars[k] {
			continue
		}
		gv, inG := g.Env[k]
		bv, inB := b.Env[k]
		hidden := has(there.Redacted, k)
		inG = inG || hidden
		if (inG == inB && gv == bv && !hidden) || (hidden && bv != "") {
			continue // the same, or a hidden value that cannot be compared
		}
		if len(k) >= 3 && words[k] {
			f := Factor{Kind: "env", Name: k, Hidden: secret[k]}
			value := func(v string, ok bool) string {
				if !ok {
					return "not set"
				}
				if len(v) > longestValue && !secret[k] {
					return "set (too long to show)"
				}
				return f.show(&v)
			}
			was := value(gv, inG)
			if hidden {
				was = "set (hidden)"
			}
			row(k, was, value(bv, inB), "   <- named in the output")
			continue
		}
		switch {
		case expectedVars.MatchString(k):
		case inG && !inB:
			missing = append(missing, k)
		case inG && inB && bv == "":
			empty = append(empty, k)
		case inG && inB:
			changed = append(changed, k)
		}
	}

	if there.OS != here.OS || there.Arch != here.Arch {
		row("machine", there.OS+"/"+there.Arch, here.OS+"/"+here.Arch, "")
	}
	if gz, bz := g.zone(), b.zone(); gz != "" && bz != "" && gz != bz {
		row("time zone", gz, bz, "")
	}
	for _, k := range []string{"LANG", "LC_ALL"} {
		if !words[k] && g.Env[k] != b.Env[k] {
			row(k, orNotSet(g.Env, k), orNotSet(b.Env, k), "")
		}
	}
	// The action reads the command's output through a pipe, as a runner does,
	// so only the saved side can say anything about a terminal.
	if g.TTY[0] {
		row("terminal", "yes", "no", "")
	}
	if g.Umask != b.Umask {
		row("umask", fmt.Sprintf("%03o", g.Umask), fmt.Sprintf("%03o", b.Umask), "")
	}
	if g.NoFile != b.NoFile {
		limit := func(n uint64) string {
			if n == 0 {
				return "unlimited"
			}
			return fmt.Sprint(n)
		}
		row("open-file limit", limit(g.NoFile), limit(b.NoFile), "")
	}
	for _, spec := range resourceSpecs {
		gl, bl := spec.get(g.Limits), spec.get(b.Limits)
		if gl != nil && bl != nil && !sameLimit(gl, bl) {
			row(spec.name, formatLimit(spec, gl), formatLimit(spec, bl), "")
		}
	}

	out := rows.String()
	list := func(title string, l []string) {
		l = slices.DeleteFunc(l, func(k string) bool { return k == "LANG" || k == "LC_ALL" })
		if len(l) == 0 {
			return
		}
		more := ""
		if len(l) > namesShown {
			more = fmt.Sprintf(" and %d more", len(l)-namesShown)
			l = l[:namesShown]
		}
		if out != "" {
			out += "\n"
		}
		out += title + ":\n  " + clean(strings.Join(l, ", "), 1000) + more + "\n"
	}
	list("Set where it works, but not here", missing)
	list("Empty here, but not where it works", empty)
	list("Set in both, with different values", changed)

	// PATH folders from another computer rarely exist here, so only show a few.
	var dirs []string
	have := splitPathOf(here.OS, b.Env["PATH"])
	for _, d := range splitPathOf(there.OS, g.Env["PATH"]) {
		if d != "" && !has(have, d) && !has(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	list("PATH folders only where it works", dirs)
	return out
}

func orNotSet(env map[string]string, k string) string {
	v, ok := env[k]
	switch {
	case !ok:
		return "not set"
	case len(v) > longestValue:
		return "set (too long to show)"
	}
	return clean(v, longestValue)
}
