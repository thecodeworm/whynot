package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type printer struct {
	w     io.Writer
	color bool
}

func newPrinter(f *os.File) printer {
	return printer{f, isTerminal(f) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && readsEscapes(f)}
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

// longestCopy is how much of a value goes in a line to copy. One that is cut
// short would be wrong without looking wrong.
const longestCopy = 2000

func printable(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

const (
	missing   = "<the value it has where it works>"
	tooLong   = "\n       (it is too long to show here, so copy it from where it works)"
	needsBash = "\n       (this way of writing it needs bash or zsh)"
)

// shellValue writes a value so that a shell reads it back exactly. Line breaks,
// and characters that control a terminal, are written as \n and \033. The note
// says what is special about it, if anything.
func shellValue(s string) (text, note string) {
	switch {
	case len(s) > longestCopy:
		return missing, tooLong
	case printable(s):
		return shellQuote(s), ""
	}
	start, end, quote, percent := `"$(printf '`, `')"`, `'\''`, "%%"
	ansiC := strings.HasPrefix(s, "-")
	if !ansiC {
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
				ansiC = true
				break
			}
			i += size
		}
	}
	if ansiC { // an octal escape next to a digit or leading minus needs ANSI-C quoting
		start, end, quote, percent, note = "$'", "'", `\'`, "%", needsBash
	} else if strings.HasSuffix(s, "\n") { // which $(...) would take off
		start, end, quote, percent, note = "$'", "'", `\'`, "%", needsBash
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '%':
			b.WriteString(percent)
		case r == '\'':
			b.WriteString(quote)
		case unicode.IsPrint(r) && size > 0 && (r != utf8.RuneError || size > 1):
			b.WriteRune(r)
		default:
			for _, c := range []byte(s[i : i+size]) {
				fmt.Fprintf(&b, `\%03o`, c)
			}
		}
		i += size
	}
	return start + b.String() + end, note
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

// shown reports whether show prints the value itself, rather than a word for
// not set, empty or hidden.
func (f Factor) shown(v *string) bool {
	if v == nil || *v == "" {
		return false
	}
	return !(f.Kind == "env" && (f.Hidden || *v == hiddenValue || isSecret(f.Name, *v)))
}

// showPair returns both values of a factor, short enough for the place they are
// printed in. When the two would be cut to the same text although they differ,
// it keeps the part where they differ instead, so they never look the same.
func (f Factor) showPair(limit int) (good, bad string) {
	good, bad = clean(f.show(f.Good), limit), clean(f.show(f.Bad), limit)
	if good != bad || !f.shown(f.Good) || !f.shown(f.Bad) {
		return good, bad
	}
	return differ(*f.Good, *f.Bad, limit)
}

// differ shortens two values that look the same after cutting, keeping the part
// where they differ. It works on runes, so no character is cut in half, and it
// cleans the text first, because a value can come from another machine.
func differ(a, b string, limit int) (string, string) {
	if limit < 8 {
		limit = 8
	}
	ra := []rune(clean(a, len([]rune(a))))
	rb := []rune(clean(b, len([]rune(b))))
	same := 0
	for same < len(ra) && same < len(rb) && ra[same] == rb[same] {
		same++
	}
	start := same - limit/3 // keep a little of what comes before the difference
	if start < 0 {
		start = 0
	}
	return window(ra, start, limit), window(rb, start, limit)
}

// window cuts r to at most limit runes from start, and marks what it left out.
func window(r []rune, start, limit int) string {
	prefix := ""
	if start > 0 {
		prefix = "..."
	}
	room := limit - len(prefix)
	if room < 1 {
		room = 1
	}
	end := start + room
	if end > len(r) {
		end = len(r)
	}
	s := prefix + string(r[start:end])
	if end < len(r) {
		s += "..."
	}
	return s
}

// setup prints one place's settings, for the top of a CI log.
func (p printer) setup(s Snapshot) {
	c := s.Context
	limit := "unlimited"
	if c.NoFile > 0 {
		limit = fmt.Sprint(c.NoFile)
	}
	rows := [][2]string{
		{"folder", c.Cwd}, {"machine", s.OS + "/" + s.Arch}, {"user", fmt.Sprintf("uid %d", s.UID)}, {"time zone", c.zone()},
		{"terminal", ttyText(c.TTY)}, {"umask", fmt.Sprintf("%03o", c.Umask)}, {"open files", limit},
	}
	for _, spec := range resourceSpecs {
		if l := spec.get(c.Limits); l != nil {
			rows = append(rows, [2]string{spec.setupKey, formatLimit(spec, l)})
		}
	}
	for _, r := range rows {
		// Windows has nothing to say for some of these.
		if s.OS == "windows" && (r[1] == "" || has([]string{"user", "umask", "open files"}, r[0])) {
			continue
		}
		p.f("%-14s %s\n", r[0], clean(r[1], 400))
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
	if len(factors) > 0 {
		p.f("%s %s %s\n", pad("", 24), p.bold(pad(heads[0], 34)), p.bold(heads[1]))
		for _, f := range factors {
			if f.Name == "PATH" && f.Good != nil && f.Bad != nil {
				g, b := f.dirs()
				p.f("%s %s %s\n", pad("PATH", 24), pad(fmt.Sprintf("%d folders", len(g)), 34), fmt.Sprintf("%d folders", len(b)))
				p.only(heads[0], g, b)
				p.only(heads[1], b, g)
				p.samePlaces(heads, g, b)
				continue
			}
			good, bad := f.showPair(30)
			p.f("%s %s %s\n", pad(clean(f.Name, 20), 24), pad(good, 34), bad)
		}
	}
	heading := "Differences whynot cannot switch"
	if len(factors) > 0 {
		heading = "\n" + heading
	}
	p.untested(heading, untested)
	p.unchecked(unchecked)
}

func (p printer) only(who string, a, b []string) {
	for _, d := range a {
		if !has(b, d) {
			p.f("  only in %s: %s\n", who, clean(d, 200))
		}
	}
}

// samePlaces says how two PATHs with the same folders differ: in order, or in
// how many times a folder is listed. Folders that only one side has are shown
// by only, so nothing is said here for them.
func (p printer) samePlaces(heads [2]string, g, b []string) {
	if slices.Equal(g, b) || !sameFolders(g, b) {
		return
	}
	if slices.Equal(sorted(g), sorted(b)) { // each folder is listed as often on both sides
		for i := range g {
			if g[i] != b[i] {
				p.f("  same folders, in a different order\n")
				p.f("  folder %d: %s, but %s in %s\n", i+1, clean(g[i], 200), clean(b[i], 200), heads[1])
				return
			}
		}
	}
	count := func(l []string, d string) (n int) {
		for _, x := range l {
			if x == d {
				n++
			}
		}
		return n
	}
	for _, d := range g {
		if n, m := count(g, d), count(b, d); n != m {
			p.f("  same folders, but %s is listed %s in %s and %s in %s\n", clean(d, 200), times(n), heads[0], times(m), heads[1])
			return
		}
	}
}

func sorted(l []string) []string {
	s := slices.Clone(l)
	slices.Sort(s)
	return s
}

func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

func (p printer) unchecked(u []string) {
	if len(u) > 0 {
		p.f("\nThese hold hidden values, so whynot could not tell if they differ:\n  %s\n", clean(strings.Join(u, ", "), 300))
	}
}

func (p printer) untested(heading string, u []string) {
	if len(u) == 0 {
		return
	}
	p.f("%s:\n", heading)
	for _, s := range u {
		p.f("  - %s\n", clean(s, 400))
	}
}

func lastLines(s string, n int) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, "  | "+clipMiddle(l, 150))
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return strings.Join(out, "\n")
}

// clipMiddle is clean for an error line. A long one often starts with a path and
// ends with the reason, so it loses its middle and keeps both.
func clipMiddle(s string, limit int) string {
	r := []rune(clean(s, len(s)))
	if len(r) <= limit {
		return string(r)
	}
	head := limit / 3
	return string(r[:head]) + "..." + string(r[len(r)-(limit-head):])
}

// folders names parts of PATH. An empty one means the current folder.
func folders(dirs []string) string {
	names := make([]string, len(dirs))
	for i, d := range dirs {
		if names[i] = d; d == "" {
			names[i] = "the current folder (an empty part)"
		}
	}
	return clean(strings.Join(names, " and "), 2000)
}

func sameFolders(a, b []string) bool {
	in := func(a, b []string) bool {
		return !slices.ContainsFunc(a, func(d string) bool { return !has(b, d) })
	}
	return in(a, b) && in(b, a)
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
		dirs := folders(f.Add)
		s := "PATH is missing " + dirs
		if f.Front {
			s = "PATH needs " + dirs + " first, so a different version of a program gets used"
		} else if lost != "" {
			s += fmt.Sprintf(", so `%s` is not found", lost)
		}
		return s
	case f.Name == "PATH" && f.Kind == "env" && len(f.Drop) > 0:
		return "PATH also has " + folders(f.Drop) + " where it fails, so a different version of a program gets used"
	case f.Kind == "env" && f.Name == "PATH" && f.Good != nil && f.Bad != nil:
		g, b := f.dirs()
		if sameFolders(g, b) {
			return "PATH lists folders in a different order, so a different version of a program gets used"
		}
		return "PATH has other folders where it fails, and needs the same ones in the same order as where it works"
	case f.Kind == "env" && f.Bad == nil:
		return f.Name + " is not set where it fails"
	case f.Kind == "env" && f.Good == nil:
		return fmt.Sprintf("%s is set where it fails (%s), but not where it works", f.Name, f.show(f.Bad))
	case f.Kind == "env":
		good, bad := f.showPair(70)
		return fmt.Sprintf("%s is %s where it fails, but %s where it works", f.Name, bad, good)
	case f.Kind == "cwd":
		good, bad := f.showPair(400)
		return fmt.Sprintf("it runs in %s instead of %s", bad, good)
	case f.Kind == "tty":
		if strings.HasPrefix(*f.Bad, "no") {
			return "there is no terminal where it fails, and the command needs one"
		}
		return fmt.Sprintf("the terminal is different (%s, but %s where it works)", *f.Bad, *f.Good)
	}
	good, bad := f.showPair(70)
	return fmt.Sprintf("%s is %s where it fails, but %s where it works", f.Name, bad, good)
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
	if s := systemFix(f, place, value); s != "" {
		return s
	}
	switch f.Kind {
	case "env":
		return envFix(f, place, value, lost, fixed)
	case "cwd":
		if place == "launchd" {
			if !utf8.ValidString(value) {
				return "set the folder in the job's .plist file with WorkingDirectory"
			}
			return fmt.Sprintf("add to the job's .plist file:\n    <key>WorkingDirectory</key>\n    <string>%s</string>", xmlEscape(value))
		}
		s := cwdFix(f, place, value)
		if typed, p, err := program(fixed); err == nil && fixed.Script == "" && filepath.Dir(p) == value {
			// $0 only leads to the script if it was found, and a name such as
			// ./job.sh is not found from another folder.
			top := "at the top of a shell script:  cd \"$(dirname \"$0\")\""
			if filepath.IsAbs(typed) {
				s += "\n       or, " + top
			} else if full, note := shellValue(p); note == "" {
				s += "\n       or run it as " + full + ", with this " + top
			}
		}
		return s
	case "umask":
		if place == "systemd" {
			return inService + "UMask=" + value
		}
		return "umask " + value + "   (before the command)"
	case "nofile":
		if place == "systemd" {
			if value == "unlimited" {
				value = "infinity"
			}
			return inService + "LimitNOFILE=" + value
		}
		return "ulimit -n " + value + "   (before the command)"
	default:
		if spec, ok := specByKind(f.Kind); ok {
			if s := ulimitFix(spec, spec.get(fixed.Limits)); s != "" {
				return s
			}
		}
	case "tty":
		return "tell the command not to ask, often with --yes, -y or --non-interactive\n       for a simple yes/no question:  yes | your-command"
	case "command":
		lines := strings.Split(strings.TrimRight(value, "\n"), "\n")
		if len(lines) == 1 {
			return "use the same command: " + clean(value, len(value))
		}
		s := "use the same command:"
		for _, l := range lines {
			s += "\n       " + clean(l, len(l))
		}
		return s
	}
	return ""
}

var sharedFunction = regexp.MustCompile(`^BASH_FUNC_(.*)(?:%%|\(\))$`)

// inService is where a line for systemd goes.
const inService = "add to [Service]:\n       "

// cwdFix says how to start in the folder where the command works.
func cwdFix(f Factor, place, dir string) string {
	quoted, note := shellValue(dir)
	long := "" // the other notes are about shells
	if note == tooLong {
		dir, long = missing, note
	}
	switch place {
	case "systemd":
		// systemd takes the rest of the line as the path, so quotes would be a
		// part of it. It drops a space at the end, and joins lines at a \.
		if printable(dir) && strings.TrimRight(dir, ` \`) == dir {
			return inService + "WorkingDirectory=" + strings.ReplaceAll(dir, "%", "%%") + long
		}
		return "a unit file cannot hold this folder, so go there near the top of the script:\n       cd " + quoted + note
	case "github", "clean-ci":
		if place == "clean-ci" && f.Bad != nil {
			// The checkout is in another folder on the CI machine.
			if rel, err := filepath.Rel(*f.Bad, dir); err == nil && filepath.IsLocal(rel) {
				dir = rel
			}
		}
		if utf8.ValidString(dir) {
			return "add it to the step:\n       working-directory: " + yamlValue(dir) + long
		}
	}
	return "cd " + quoted + " && ...   (before the command)" + note
}

// yamlValue writes a value for a workflow file. YAML reads "\n" and "\u202e" in
// double quotes the way Go writes them. GitHub looks for ${{ in it too.
func yamlValue(s string) string {
	return strings.ReplaceAll(strconv.Quote(s), "${{", "${{ '${{' }}")
}

// envFix says how to set a variable where the command fails. People copy the
// line, so it holds the exact value, or says that it does not.
func envFix(f Factor, place, value, lost string, fixed Context) string {
	secret := f.Hidden || value == hiddenValue || isSecret(f.Name, value)
	if m := sharedFunction.FindStringSubmatch(f.Name); m != nil && f.Good != nil {
		name := "the function"
		if plainWord.MatchString(m[1]) {
			name += " " + m[1]
		}
		return "define " + name + " in the script itself, because only bash passes a function on, and only to bash"
	}
	quoted, note := shellValue(value)
	if secret {
		value, quoted, note = "<your value>", "<your value>", ""
	} else if note == tooLong {
		value = missing
	}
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
		if quoted == value { // the < in it is not for the shell
			quoted = shellQuote(value)
		}
		return "run it like this:  env -- " + shellQuote(f.Name+"=") + quoted + " your-command" + note
	}
	if f.Good == nil {
		if place == "systemd" {
			return inService + "UnsetEnvironment=" + f.Name
		}
		return "unset " + f.Name + "   (before the command)"
	}
	export := "export " + f.Name + "=" + quoted
	inScript := func(why string) string {
		return why + ", so set it near the top of the script:\n       " + export + note
	}
	long := "" // the other notes are about shells
	if note == tooLong {
		long = note
	}
	switch place {
	case "cron":
		line, ok := crontabValue(value)
		if !ok {
			return inScript("a crontab cannot hold this value")
		}
		return fmt.Sprintf("add this line at the top of your crontab:\n       %s=%s", f.Name, line) + long
	case "busybox-cron":
		if f.Name == "SHELL" {
			return "add this line at the top of your crontab:\n       SHELL=" + clean(value, 300)
		}
		return inScript("BusyBox cron, as on Alpine, takes no variables in a crontab")
	case "ssh":
		return "add this line near the top of the script, since ssh does not load all of .bashrc or .zshrc:\n       " + export + note
	case "sudo":
		if f.Name == "PATH" {
			what := "the program"
			if lost != "" {
				what = "`" + lost + "`"
			}
			return "use the full path of " + what + ", because sudo can reset PATH when sudoers sets `secure_path` (`--preserve-env=PATH` does not override it)"
		}
		if secret {
			return "set it inside the script, or pass it with `sudo --preserve-env=" + f.Name + " ...` (requires `SETENV` in sudoers)"
		}
		return "set it near the top of the script:\n       " + export + "   (or `sudo --preserve-env=" + f.Name + " ...` if sudoers allows `SETENV`, or `sudo " + f.Name + "=" + quoted + " ...`)" + note
	case "github", "clean-ci":
		if f.Name == "SHELL" && fixed.Script != "" {
			// A step does not look at the SHELL variable.
			shell := clean(filepath.Base(value), 100)
			switch shell {
			case "bash", "sh":
				return "set the shell of the step:\n       shell: " + shell
			}
			return "set the shell of the step, and install it in an earlier step if the machine does not have it:\n       shell: " + shell + " {0}"
		}
		if has(f.Add, "") {
			return "give the program with its folder, such as ./" + orThis(lost, "program")
		}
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
				if printable(d) {
					l = append(l, fmt.Sprintf(`echo %s >> "$GITHUB_PATH"`, shellQuote(d)))
				}
			}
			if len(l) == len(f.Add) {
				return "add a step before this one:\n       " + strings.Join(l, "\n       ")
			}
		}
		if secret {
			return fmt.Sprintf("add it to the step's env:\n       %s: ${{ secrets.%s }}", f.Name, f.Name)
		}
		if !utf8.ValidString(value) {
			return inScript("a workflow file cannot hold this value")
		}
		return fmt.Sprintf("add it to the step's env:\n       %s: %s", f.Name, yamlValue(value)) + long
	case "systemd":
		if !utf8.ValidString(value) {
			return inScript("a unit file cannot hold this value")
		}
		// systemd reads a single % as the start of a specifier.
		return inService + "Environment=" + strings.ReplaceAll(strconv.Quote(f.Name+"="+value), "%", "%%") + long
	case "launchd":
		if !utf8.ValidString(value) {
			return inScript("a plist file cannot hold this value")
		}
		val := xmlEscape(value)
		if secret {
			val = "&lt;your value&gt;"
		}
		return fmt.Sprintf("add to the job's .plist file:\n    <key>EnvironmentVariables</key>\n    <dict>\n        <key>%s</key>\n        <string>%s</string>\n    </dict>", xmlEscape(f.Name), val) + long
	}
	return export + note
}

func orThis(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// crontabValue writes a value for a line such as NAME=value in a crontab. cron
// takes quotes off, and spaces at the ends unless they are in quotes. Debian's
// takes spaces off the end even then. ok is false when there is no way to
// write it.
func crontabValue(v string) (line string, ok bool) {
	if !printable(v) || strings.HasSuffix(v, " ") {
		return "", false
	}
	if v != "" && !strings.ContainsAny(v[:1], ` '"`) {
		return v, true
	}
	for _, q := range []string{`"`, "'"} {
		if !strings.Contains(v, q) {
			return q + v + q, true
		}
	}
	return "", false
}

func (p printer) report(r Report, recordedExit int, recordedErr string) {
	if r.BadPlace == "sudo" && r.works(recordedExit) {
		p.f("The command passed in the simulated sudo environment (%s).\n", runs(r.Runs))
		return
	}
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
		if recordedExit == 0 && len(r.Untested) == 0 {
			p.f("%s there too: that setup is the same as this one (%s).\n", p.style("32", "It works"), runs(r.Runs))
			return
		}
		if recordedExit == 0 {
			p.f("No clear answer. The command passed here, but part of that setup could not be recreated.\n")
			break
		}
		p.f("Nothing whynot can test is different between the two runs.\n")
	case "good-fails":
		if r.Failure.TimedOut {
			p.f("The command did not finish in time here, so there is nothing to compare against.\n")
			p.f("If it is just slow, use a longer --timeout.\n")
			if r.Failed.TTY[0] && lastPrompt(r.Failure.Output) != "" {
				p.f("If it waits for an answer, give it one with --input.\n")
			}
		} else {
			p.f("The command fails here too, so there is nothing to compare against.\n")
			p.f("Get it working here first.\n")
			if hint := commandHint(r.Failed); hint != "" {
				p.f("%s\n", hint)
			}
		}
		if r.Detail != "" {
			p.f("  %s\n", clean(r.Detail, 200))
		}
		if t := lastLines(r.Failure.Output, 5); t != "" {
			p.f("\n%s\n", t)
		}
	case "bad-passes":
		if recordedExit == 0 && !r.works(recordedExit) {
			p.f("No clear answer. The command passed (%s), but part of that setup could not be recreated.\n", runs(r.Runs))
			break
		}
		if recordedExit == 0 {
			p.f("%s there too (%s).\n", p.style("32", "It works"), runs(r.Runs))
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
	if c := r.reportClue(recordedExit, recordedErr); c != "" {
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
	p.untested("\nDifferences whynot cannot test here", r.Untested)
	p.unchecked(r.Unchecked)
}

// Keep unproven hints separate from the causes established by test runs.
func (r Report) reportClue(recordedExit int, recordedErr string) string {
	if r.Status == "found" || r.Status == "needs-input" || r.works(recordedExit) {
		return ""
	}
	c := ""
	if f := newFailing(r.Failed, r.Failure.Code); r.Status == "bad-passes" { // it only failed when it was recorded
		f.code = recordedExit
		if c = textClue(recordedErr, f); c == "" {
			if c = clue(recordedErr, f); c == "" {
				c = localeWarningClue(recordedErr)
			}
		}
	} else if c = textClue(r.Failure.Output, f); c == "" {
		if c = fileClue(r.Failure.Output, f); c == "" && r.Status != "good-fails" {
			c = clue(r.Failure.Output, f)
		}
		if c == "" {
			c = localeWarningClue(r.Failure.Output)
		}
	}
	return c
}

func runs(n int) string {
	if n == 1 {
		return "1 test run"
	}
	return fmt.Sprintf("%d test runs", n)
}

// works says if the command also works in a place where it was not recorded.
// It does not count when part of that place could not be recreated.
func (r Report) works(recordedExit int) bool {
	return recordedExit == 0 && len(r.Untested) == 0 && (r.Status == "bad-passes" || r.Status == "same")
}

// about prints what is not certain about the setup that was tested.
func (p printer) about(notes []string) {
	for _, n := range notes {
		p.f("\nNote: %s\n", clean(n, 2000))
	}
}

// commandHint explains why a bare command may not be found.
func commandHint(c Context) string {
	argv := c.argv()
	if len(argv) == 0 {
		return ""
	}

	name := argv[0]
	if name == "" || strings.ContainsAny(name, `/\\`) {
		return ""
	}

	_, _, err := findProgram(name, c)
	if err == nil || !strings.HasSuffix(err.Error(), ": command not found") {
		return ""
	}

	displayName := clean(name, 100)
	if executable(filepath.Join(c.Cwd, name)) {
		return fmt.Sprintf("`%s` is in this folder. Run it as `./%s`.", displayName, displayName)
	}

	return fmt.Sprintf("If `%s` is an alias or a function, only your own shell knows it. Give whynot the command that it stands for.", displayName)
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
