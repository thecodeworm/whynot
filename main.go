// whynot finds out why a command works in one place and fails in another.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var version = "dev"

const usage = `whynot: find out why a command works here but not there

Will it work there? Checks right now, without waiting:
  whynot cron -- ./backup.sh       in cron
  whynot ci -- ./test.sh           on a clean CI machine, like GitHub Actions
  whynot ssh -- ./deploy-check.sh  over ssh, without a terminal
  whynot sudo -- ./check.sh        simulate sudo variables as your account
  whynot systemd -- ./check.sh     as a systemd service

It worked here and failed there. Record both, then ask:
  whynot record -- ./backup.sh     run a command and remember how it was run
  whynot explain                   compare the last pass and the last fail

  whynot explain good.json bad.json
Just compare two setups, running nothing:
  whynot env -o ci.json            save this setup (folder, variables, and more)
  whynot diff ci.json              compare a saved setup with this shell
  whynot diff --json ci.json       print the differences as JSON
  whynot summary log.txt           Markdown about a failure, for GitHub Actions

  whynot list                      show recordings
  whynot show NAME                 inspect one recording without running it
  whynot clean                     delete all recordings, or --older-than 7d
  whynot completion zsh            tab completion (bash, zsh or fish)

Use -c for shell code:             whynot cron -c 'source .env && ./run'

explain, cron, ci, ssh, sudo and systemd run your command many times (often 20
to 50). They ask first. Do not use them on something like a deploy.

'whynot help COMMAND' shows more about one command.

Options for record:   -o FILE      save the recording to FILE
Options for summary:  --clue-file FILE  save just the clue to FILE
Options for explain, cron, ci, ssh, sudo and systemd:
  --yes                do not ask before running
  --list               only list the differences, run nothing
  --json               print the answer as JSON
  --input TEXT         type this when the command asks a question (repeatable)
  --timeout 30s        stop each run after this long
  --max-runs 100       give up after this many runs

Exit codes: 0 it works there, or explain found the cause. 1 it fails there.
            2 wrong usage. 3 no clear answer.
`

func main() { os.Exit(run(os.Args[1:])) }

func fail(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "whynot: "+format+"\n", a...)
	return 2
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Print(usage)
		return 2
	}
	name, rest := args[0], args[1:]
	switch name {
	case "--version", "-v":
		name = "version"
	case "--help", "-h":
		name = "help"
	}
	help, known := commandHelp[name]
	if !known {
		if suggestion := suggestCommand(name); suggestion != "" {
			return fail("unknown command %q. Did you mean '%s'?", name, suggestion)
		}
		return fail("unknown command %q. Try 'whynot help'.", name)
	}
	if wantsHelp(rest) {
		fmt.Println(help)
		return 0
	}
	switch name {
	case "record":
		return cmdRecord(rest)
	case "explain":
		return cmdExplain(rest)
	case "cron", "ci", "ssh", "sudo", "systemd":
		return cmdPlace(name, rest)
	case "env":
		return cmdEnv(rest)
	case "diff":
		return cmdDiff(rest)
	case "summary":
		return cmdSummary(rest)
	case "show":
		return cmdShow(rest)
	case "list":
		return cmdList(rest)
	case "completion":
		return cmdCompletion(rest)
	case "help":
		if len(rest) > 1 {
			return fail("help takes one command, but got %q too", rest[1])
		}
		if len(rest) == 1 {
			if commandHelp[rest[0]] == "" {
				return fail("unknown command %q. Try 'whynot help'.", rest[0])
			}
			fmt.Println(commandHelp[rest[0]])
			return 0
		}
		fmt.Print(usage)
		return 0
	}
	if name == "clean" {
		return cmdClean(rest)
	}
	// The rest take no arguments. Refuse any, so a typo is not ignored.
	if len(rest) > 0 {
		return fail("%s takes no arguments, but got %q", name, rest[0])
	}
	fmt.Println("whynot", buildVersion())
	return 0
}

// suggestCommand returns a close command name, resolving ties alphabetically.
func suggestCommand(input string) string {
	inputLength := len([]rune(input))

	if inputLength < 3 {
		return ""
	}

	maxDistance := 2
	if inputLength <= 4 {
		maxDistance = 1
	}

	best := ""
	bestDistance := maxDistance + 1

	for command := range commandHelp {
		distance := editDistance(input, command)

		if distance < bestDistance ||
			(distance == bestDistance && distance <= maxDistance &&
				(best == "" || command < best)) {
			best = command
			bestDistance = distance
		}
	}

	if bestDistance > maxDistance {
		return ""
	}

	return best
}

// editDistance calculates Levenshtein distance between two strings.
func editDistance(a, b string) int {
	ar := []rune(a)
	br := []rune(b)

	previous := make([]int, len(br)+1)
	current := make([]int, len(br)+1)

	for j := range previous {
		previous[j] = j
	}

	for i := 1; i <= len(ar); i++ {
		current[0] = i

		for j := 1; j <= len(br); j++ {
			cost := 0
			if ar[i-1] != br[j-1] {
				cost = 1
			}

			current[j] = min(
				previous[j]+1,
				min(current[j-1]+1, previous[j-1]+cost),
			)
		}

		previous, current = current, previous
	}

	return previous[len(br)]
}

// wantsHelp looks for --help among whynot's own options, not the command's.
func wantsHelp(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--help" || a == "-help" || a == "-h":
			return true
		case a == "--" || !strings.HasPrefix(a, "-"):
			return false
		case takesValue[strings.TrimLeft(a, "-")]:
			i++
		}
	}
	return false
}

var takesValue = map[string]bool{"o": true, "c": true, "timeout": true, "max-runs": true, "input": true, "setup": true, "exit": true, "clue-file": true}

const runOptions = `
  --yes            do not ask before running
  --list           only list the differences, run nothing
  --json           print the answer as JSON
  --input TEXT     type this when the command asks a question (repeatable)
  --timeout 30s    stop each run after this long
                   (normally 3 times the recorded run, and at least 10s)
  --max-runs 100   give up after this many runs`

const placeExit = `

Exit codes: 0 it works there, 1 it fails there, 2 wrong usage, 3 no clear answer`

var commandHelp = map[string]string{
	"cron": `whynot cron [options] -- COMMAND
whynot cron [options] -c 'SHELL CODE'

Checks a command against cron's setup: a short PATH, /bin/sh, your home
folder, and no terminal. Runs it many times, and asks first.

With -c, give the code as it is in your crontab: cron cuts it off at a %,
unless you write \%. (Not on Alpine, where % is a normal character.)
` + runOptions + placeExit,
	"ci": `whynot ci [options] -- COMMAND
whynot ci [options] -c 'SHELL CODE'

Checks a command against a clean CI machine: CI=true, UTC time, only basic
programs, the top folder of the Git checkout, and no terminal. Hosted runners
have more programs installed. Runs it many times, and asks first.
` + runOptions + placeExit,
	"ssh": `whynot ssh [options] -- COMMAND
whynot ssh [options] -c 'SHELL CODE'

Checks a command as "ssh HOST COMMAND" would run it on this machine: your
account, but with only the startup files that ssh loads, and no terminal.
.bashrc and .zshrc are mostly not among them. On systems where bash does load
.bashrc, such as Debian and Ubuntu, whynot says what su would not have.
It does not connect anywhere. Runs the command many times, and asks first.
` + runOptions + placeExit,
	"sudo": `whynot sudo [options] -- COMMAND
whynot sudo [options] -c 'SHELL CODE'

Imitates sudo variables without calling sudo. Local rules can differ.
Runs the command many times as your account and asks first. It cannot test
root permissions. Only use commands that do not elevate privileges.
` + runOptions + placeExit,
	"systemd": `whynot systemd [options] -- COMMAND
whynot systemd [options] -c 'SHELL CODE'

Checks a command as a systemd service would run it: the folder /, few
variables, a short PATH and no terminal. It imitates a unit that sets only
User= to your account, or, when you are root, a unit without User=. It does not
read your unit files. Linux only. Runs the command many times, and asks first.

With -c, the code runs as in ExecStart=/bin/sh -c.
` + runOptions + placeExit,
	"record": `whynot record [-o FILE] -- COMMAND
whynot record [-o FILE] -c 'SHELL CODE'

Runs a command once, as normal, and remembers how it was run. Passes through
its output and exit code. -o saves to FILE instead of ~/.whynot.`,
	"explain": `whynot explain [options]
whynot explain [options] PASSED FAILED

Finds what makes the failed run fail. Uses the latest recordings of the same
command, or two files or names from 'whynot list'. Runs the command many
times, and asks first.
` + runOptions + `

Exit codes: 0 cause found, 2 wrong usage, 3 no clear answer`,
	"env": `whynot env [-o FILE]

Prints this setup: folder, time zone, terminal, limits and variables. Secrets
are hidden. Handy at the top of a CI job. -o saves it for 'whynot diff'.`,
	"diff": `whynot diff [--json] SAVED
whynot diff [--json] SAVED SAVED

Compares a saved setup with this shell, or two with each other. Runs nothing.
--json prints each difference with first and second values in the same order.
Secrets are hidden.`,
	"summary": `whynot summary [--setup SAVED] [--exit N] [--clue-file FILE] OUTPUT

Writes a Markdown report about a command that just failed here, from a file
with its output. Runs nothing. Anything it says about the cause is a clue,
not proven. --setup compares this shell with one saved by 'whynot env -o'.
--clue-file writes just the clue to FILE, leaving it empty if there is none.
The GitHub Action uses it.`,
	"show": `whynot show NAME

Prints the command, time, place, result and setup saved in one recording.
Use whynot list to find its name. Nothing runs.`,
	"list": `whynot list [--json]

Shows recordings, newest first.`,
	"clean": `whynot clean [--older-than AGE]

Deletes every recording in ~/.whynot, also damaged ones.

  --older-than 7d   delete only recordings made more than this long ago,
                    such as 7d, 36h or 90m. Damaged ones are kept.`,
	"completion": `whynot completion bash|zsh|fish

Prints tab completion for your shell. For example, in ~/.zshrc after compinit:
  source <(whynot completion zsh)`,
	"version": "whynot version\n\nPrints the version.",
	"help":    "whynot help [COMMAND]",
}

func buildVersion() string {
	if version != "dev" {
		return version
	}
	// Set when installed with 'go install ...@v1.2.3'.
	if i, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(i.Main.Version, "v") {
		return i.Main.Version
	}
	return version
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func cmdRecord(args []string) int {
	fs := newFlags("record")
	out := fs.String("o", "", "")
	script := fs.String("c", "", "")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if (*script == "") == (fs.NArg() == 0) {
		return fail("give one command, like: whynot record -- ./backup.sh")
	}
	s, err := capture(fs.Args(), *script)
	if err != nil {
		return fail("%v", err)
	}
	record(&s)
	code := s.ExitCode
	c := ansi.ReplaceAllString(s.Context.command(), "")
	if *script != "" { // --token "$TOKEN" only names one
		c = reference.ReplaceAllString(c, "true")
	}
	if hideSecrets(c, s.Context.Env) != c {
		fmt.Fprintln(os.Stderr, "whynot: careful, the command itself looks like it holds a secret, and it is saved as typed")
	}
	s.redact()
	path, err := s.save(*out)
	if err != nil {
		// Never turn a working job into a failing one.
		fmt.Fprintf(os.Stderr, "whynot: could not save the recording: %v\n", err)
		return code
	}
	word := "passed"
	if code != 0 {
		word = fmt.Sprintf("failed (exit %d)", code)
	}
	fmt.Fprintf(os.Stderr, "whynot: %s, recorded in %s\n", word, path)
	return code
}

type explainFlags struct {
	yes, list bool
	json      bool
	timeout   time.Duration
	maxRuns   int
	input     []string
	cut       *cronCut
	about     []string // what to say about how the failing setup was made
}

func (x *explainFlags) add(fs *flag.FlagSet) {
	fs.BoolVar(&x.yes, "yes", false, "")
	fs.BoolVar(&x.list, "list", false, "")
	fs.BoolVar(&x.json, "json", false, "")
	fs.DurationVar(&x.timeout, "timeout", 0, "")
	fs.IntVar(&x.maxRuns, "max-runs", 100, "")
	fs.Func("input", "", func(s string) error { x.input = append(x.input, s); return nil })
}

func sameCommand(a, b Context) bool {
	if !a.hasCommand() || !b.hasCommand() {
		return false
	}
	if a.Script != "" || b.Script != "" {
		return a.Script == b.Script
	}
	return filepath.Base(a.Argv[0]) == filepath.Base(b.Argv[0]) &&
		strings.Join(a.Argv[1:], "\x00") == strings.Join(b.Argv[1:], "\x00")
}

func pickPair(all []Snapshot) (good, bad Snapshot, err error) {
	if len(all) == 0 {
		return good, bad, fmt.Errorf("no recordings yet. Start with: whynot record -- ./your-command")
	}
	for _, b := range all {
		if b.ExitCode == 0 {
			continue
		}
		for _, g := range all {
			if g.ExitCode == 0 && sameCommand(g.Context, b.Context) {
				return g, b, nil
			}
		}
	}
	// loadAll sorts newest first. An environment-only recording cannot be
	// either half of a pair, even if it has a passing exit code.
	var latestPass, latestFail *Snapshot
	for i := range all {
		s := &all[i]
		if !s.Context.hasCommand() {
			continue
		}
		if s.ExitCode == 0 && latestPass == nil {
			latestPass = s
		} else if s.ExitCode != 0 && latestFail == nil {
			latestFail = s
		}
	}
	switch {
	case latestPass != nil && latestFail != nil:
		return good, bad, fmt.Errorf("need one passing and one failing recording of the same command. Latest recordings do not match; latest pass: %q; latest fail: %q. See: whynot list",
			recordingCommand(latestPass.Context), recordingCommand(latestFail.Context))
	case latestFail != nil:
		return good, bad, missingRecording(all, *latestFail, "failed", "passed", "works")
	case latestPass != nil:
		return good, bad, missingRecording(all, *latestPass, "passed", "failed", "fails")
	}
	return good, bad, fmt.Errorf("need one passing and one failing recording of the same command. See: whynot list")
}

func recordingCommand(c Context) string {
	return clean(hideSecrets(c.command(), c.Env), 80)
}

func missingRecording(all []Snapshot, latest Snapshot, outcome, missing, where string) error {
	count := 0
	for _, s := range all {
		if (s.ExitCode == 0) == (latest.ExitCode == 0) && sameCommand(s.Context, latest.Context) {
			count++
		}
	}
	word := "times"
	if count == 1 {
		word = "time"
	}
	c := latest.Context
	command := recordingCommand(c)
	hint := "Record the same command where it " + where + ". See: whynot list"
	// Don't suggest copying a command if it has been cleaned, shortened or
	// had secrets hidden. It would no longer be the command we recorded.
	if command == c.command() {
		line := "whynot record -- " + command
		if c.Script != "" {
			line = "whynot record -c " + shellQuote(c.Script)
		}
		hint = "Run this where it " + where + ": " + line
	}
	return fmt.Errorf("%q %s %d %s, but there is no recording where it %s. %s",
		command, outcome, count, word, missing, hint)
}

func cmdExplain(args []string) int {
	fs := newFlags("explain")
	var x explainFlags
	x.add(fs)
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	var good, bad Snapshot
	var err error
	switch fs.NArg() {
	case 0:
		var all []Snapshot
		if all, err = loadAll(); err == nil {
			good, bad, err = pickPair(all)
		}
	case 2:
		if good, err = load(fs.Arg(0)); err == nil {
			bad, err = load(fs.Arg(1))
		}
		if err == nil && good.ExitCode != 0 && bad.ExitCode == 0 {
			good, bad = bad, good
		}
	default:
		err = fmt.Errorf("give two recordings, or none to use the latest ones")
	}
	if err != nil {
		return fail("%v", err)
	}
	if !good.Context.hasCommand() || !bad.Context.hasCommand() {
		return fail("one of these was saved by 'whynot env' and has no command. Use: whynot diff")
	}
	if good.ExitCode != 0 || bad.ExitCode == 0 {
		return fail("need one passing and one failing recording, but these both %s",
			map[bool]string{true: "passed", false: "failed"}[good.ExitCode == 0])
	}
	code := investigate(good, bad, x)
	if code == 1 { // explaining a failure is success here
		return 0
	}
	return code
}

func investigate(good, bad Snapshot, x explainFlags) int {
	if x.maxRuns < 1 || x.timeout < 0 {
		return fail("--max-runs and --timeout must be more than 0")
	}
	host, _ := os.Hostname()
	now := currentEnv()
	p := newPrinter(os.Stdout)
	if bad.Place == "cron" && bad.Host == host && thisSystem().cron().name == "busybox" {
		bad.Place = "busybox-cron" // its crontab is different, and so is the fix
	}
	if x.list {
		_, _, factors, untested, unchecked := compare(good, bad, host, now, true)
		if x.json {
			d := differences(factors, untested, unchecked)
			d.Cut, d.About = x.cut, list(x.about)
			return printJSON(d)
		}
		p.list([2]string{"works", "fails"}, factors, untested, unchecked)
		p.about(x.about)
		return 0
	}
	if good.Host != host && bad.Host != host {
		return fail("both recordings are from other machines, so this one cannot test them.\nRun explain on one of those machines, or use --list to see the differences")
	}
	if (good.OS == "windows") != (bad.OS == "windows") {
		return fail("one recording is from Windows and the other is not, so no machine can test both. Use --list to see the differences")
	}
	if len(x.input) > 0 && !hasTerminals {
		return fail("--input is typed into a terminal, and a test run has none on Windows yet")
	}
	if x.timeout == 0 {
		x.timeout = max(10*time.Second, 3*time.Duration(max(good.DurationMS, bad.DurationMS))*time.Millisecond)
	}
	if !x.yes {
		if !isTerminal(os.Stdin) {
			return fail("explain runs your command many times. Add --yes if that is safe, or --list to only compare")
		}
		// Show all of it. A recording can come from someone else, and the end of
		// a long command matters as much as the start.
		fmt.Fprintf(os.Stderr, "This will run your command many times (often 20 to 50):\n\n%s\n", everyLine(good.Context.command()))
		if c := bad.Context.command(); c != good.Context.command() {
			fmt.Fprintf(os.Stderr, "and, from the failing recording:\n\n%s\n", everyLine(c))
		}
		if good.Host != host || bad.Host != host {
			fmt.Fprint(os.Stderr, "One recording is from another machine. Only go on if you trust it.\n\n")
		}
		if good.fromFile || bad.fromFile {
			g, b, _, _, _ := compare(good, bad, host, now, false)
			if w := alsoRuns(now, g, b); len(w) > 0 {
				fmt.Fprintf(os.Stderr, "The recordings also set these, which can run other code. Only go on if you trust them:\n\n%s\n",
					everyLine(strings.Join(w, "\n")))
			}
		}
		fmt.Fprint(os.Stderr, "Is that safe? [y/N] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(os.Stderr, "Nothing was run.")
			return 2
		}
	}
	// The test runs have their own session, so nothing else ends them when the
	// terminal closes. Leave alone what is ignored, as with nohup.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	sig := make(chan os.Signal, 1)
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		if !signal.Ignored(s) {
			signal.Notify(sig, s)
		}
	}
	defer signal.Stop(sig)
	go func() {
		select {
		case <-sig:
			stop()
		case <-ctx.Done():
		}
	}()
	e := &experiment{ctx: ctx, timeout: x.timeout, maxRuns: x.maxRuns, input: x.input}
	if isTerminal(os.Stderr) && os.Getenv("TERM") != "dumb" && readsEscapes(os.Stderr) {
		e.progress = func(n int) { fmt.Fprintf(os.Stderr, "\rtest run %d...", n) }
	}
	rep := explain(e, good, bad, host, now)
	rep.Cut, rep.About = x.cut, x.about
	if none := [3]bool{}; !hasTerminals && rep.Status != "found" && good.Context.TTY == bad.Context.TTY && good.Context.TTY != none {
		rep.About = append(rep.About, "both were recorded in a terminal, and a test run has none on Windows yet. If the command needs one, that can be why.")
	}
	if e.progress != nil {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
	if x.json {
		printJSON(rep.answer(bad.ExitCode, bad.Stderr))
	} else {
		p.report(rep, bad.ExitCode, bad.Stderr)
		p.about(rep.About)
	}
	switch {
	case rep.Status == "found":
		return 1
	case rep.works(bad.ExitCode):
		return 0
	}
	return 3
}

// everyLine shows text as it is, line by line. If a line break looked like a
// space, a second command could pass for part of a comment.
func everyLine(s string) string {
	var b strings.Builder
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for _, l := range lines {
		b.WriteString("  " + clean(l, 1<<20) + "\n")
	}
	if len(lines) > 20 {
		fmt.Fprintf(&b, "\n  (%d lines. Scroll up to see them all.)\n", len(lines))
	}
	return b.String()
}

// Variables that make a shell, the system or a common program run more code
// than the command itself.
var runsCode = regexp.MustCompile(`^(BASH_ENV|ENV|SHELLOPTS|BASHOPTS|BASH_FUNC_.*|PROMPT_COMMAND|PS4|IFS|ZDOTDIR|HOME|XDG_CONFIG_HOME|` +
	`LD_.*|DYLD_.*|GCONV_PATH|PERL5.*|PYTHON(PATH|HOME|STARTUP|WARNINGS|BREAKPOINT)|NODE_(OPTIONS|PATH)|RUBY(OPT|LIB)|` +
	`(_JAVA|JDK_JAVA|JAVA_TOOL)_OPTIONS|GIT_(CONFIG|SSH|EXEC|EXTERNAL|PROXY|EDITOR|PAGER|ASKPASS|SEQUENCE).*|SSH_ASKPASS|EDITOR|VISUAL|PAGER|LESS(OPEN|CLOSE))$`)

// alsoRuns lists what else in these setups decides which code runs, if it is
// not the same in this shell.
func alsoRuns(now map[string]string, setups ...Context) []string {
	var out []string
	add := func(s string) {
		if !has(out, s) {
			out = append(out, s)
		}
	}
	cwd, _ := os.Getwd()
	for _, c := range setups {
		names := make([]string, 0, len(c.Env))
		for k := range c.Env {
			names = append(names, k)
		}
		sort.Strings(names)
		secret := secretVars(c.Env)
		for _, k := range names {
			v := c.Env[k]
			if was, ok := now[k]; (ok && was == v) || v == "" || v == hiddenValue {
				continue
			}
			switch {
			case k == "PATH":
				for _, d := range splitPath(v) {
					if st, err := os.Stat(d); d != "" && filepath.IsAbs(d) && (err != nil || !st.IsDir()) {
						continue // nothing can run from there
					}
					if !has(splitPath(now[k]), d) {
						add("programs from the folder " + shellQuote(orDot(d)))
					}
				}
			case canRunCode(k), k == "SHELL" && !usualShell(v):
				if secret[k] {
					v = "(hidden)"
				}
				add(k + "=" + strings.ReplaceAll(v, "\n", " "))
			}
		}
		if c.Cwd != cwd && c.Script == "" && strings.ContainsAny(c.Argv[0], separators) && !filepath.IsAbs(c.Argv[0]) {
			add("the command is started in " + shellQuote(c.Cwd))
		}
	}
	return out
}

func orDot(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

func usualShell(path string) bool {
	return has([]string{"/bin", "/usr/bin", "/usr/local/bin", "/opt/homebrew/bin"}, filepath.Dir(path)) &&
		(has(shells, filepath.Base(path)) || filepath.Base(path) == "fish")
}

func cmdShow(args []string) int {
	fs := newFlags("show")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if fs.NArg() != 1 || fs.Arg(0) == "" {
		return fail("show needs one recording name. Use whynot list to find one")
	}
	s, err := load(fs.Arg(0))
	if err != nil {
		return fail("%s", clean(err.Error(), 400))
	}
	command := hideSecrets(s.Context.command(), s.Context.Env)
	s.Host = hideSecrets(s.Host, s.Context.Env)
	s.Place = hideSecrets(s.Place, s.Context.Env)
	// A recording may already have hidden names, or come from an unredacted file.
	hidden := s.Redacted
	s.redact()
	s.Redacted = append(s.Redacted, hidden...)
	p := newPrinter(os.Stdout)
	p.f("Recorded %s at %s on %s\n", s.Time.Format(time.RFC3339), clean(s.Place, 80), clean(s.Host, 120))
	if command != "" {
		p.f("Command: %s\nExit code: %d\n", clean(command, 2000), s.ExitCode)
		if tail := lastLines(s.Stderr, 5); tail != "" {
			p.f("Last errors:\n%s\n", tail)
		}
	} else {
		p.f("Setup only. No command was recorded.\n")
	}
	p.f("\n")
	p.setup(s)
	return 0
}

func cmdList(args []string) int {
	fs := newFlags("list")
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if fs.NArg() > 0 {
		return fail("list takes no arguments, but got %q", fs.Arg(0))
	}
	all, err := loadAll()
	if err != nil {
		return fail("%v", err)
	}
	if *asJSON {
		return printJSON(listing(all))
	}
	if len(all) == 0 {
		fmt.Println("No recordings yet.")
	}
	for _, s := range all {
		word := "pass"
		if s.ExitCode != 0 {
			word = "FAIL"
		}
		fmt.Printf("%s  %s  %-8s  %s\n", clean(s.ID, 40), word, clean(s.Place, 20), clean(s.Context.command(), 80))
	}
	return 0
}

// parseAge reads a duration such as 36h, or a number of days such as 7d.
func parseAge(s string) (time.Duration, error) {
	var age time.Duration
	var err error
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n uint64
		const day = 24 * time.Hour
		n, err = strconv.ParseUint(days, 10, 64)
		if err == nil && n <= uint64(math.MaxInt64/day) {
			age = time.Duration(n) * day
		}
	} else {
		age, err = time.ParseDuration(s)
	}
	if err != nil || age <= 0 {
		return 0, fmt.Errorf("invalid value %q for option --older-than: use an age such as 7d or 36h", s)
	}
	return age, nil
}

func cmdClean(args []string) int {
	// A typo must never delete something, so everything is checked first.
	var age time.Duration
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Func("older-than", "", func(s string) (err error) {
		age, err = parseAge(s)
		return err
	})
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if fs.NArg() > 0 {
		return fail("clean takes no arguments, but got %q", fs.Arg(0))
	}
	d, err := storeDir()
	if err != nil {
		return fail("%v", err)
	}
	n := 0
	for _, f := range recordings(d) {
		// Only delete files that really are recordings, or that have a name only
		// whynot gives. One that is damaged can still hold something private.
		s, err := loadFile(f)
		remove := err == nil || ownName(filepath.Base(f))
		if age > 0 { // only one that says when it was made can be old
			remove = err == nil && !s.Time.IsZero() && time.Since(s.Time) > age
		}
		if remove && os.Remove(f) == nil {
			n++
		}
	}
	if age > 0 {
		fmt.Printf("Deleted %d recordings.\n", n)
		return 0
	}
	halves, _ := os.ReadDir(d)
	for _, e := range halves { // left when whynot was stopped while saving
		if e.Type().IsRegular() && ownName(e.Name()) {
			_ = os.Remove(filepath.Join(d, e.Name()))
		}
	}
	fmt.Printf("Deleted %d recordings.\n", n)
	return 0
}

// optionName writes an option the way the help does: one dash for a
// one-letter name such as -o, two for a longer one such as --timeout.
func optionName(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

func flagFail(fs *flag.FlagSet, err error) int {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: -"); ok {
		msg = "unknown option " + optionName(name)
	} else if name, ok := strings.CutPrefix(msg, "flag needs an argument: -"); ok {
		msg = "option " + optionName(name) + " needs a value"
	} else if rest, ok := strings.CutPrefix(msg, "invalid boolean value "); ok {
		// Go says: invalid boolean value "maybe" for -json: parse error
		if value, tail, ok := strings.Cut(rest, " for -"); ok {
			name, tail, _ := strings.Cut(tail, ":")
			msg = "invalid value " + value + " for option " + optionName(name) + ":" + tail
		}
	} else if rest, ok := strings.CutPrefix(msg, "invalid value "); ok {
		// Go says: invalid value "abc" for flag -timeout: parse error
		if value, tail, ok := strings.Cut(rest, " for flag -"); ok {
			name, tail, _ := strings.Cut(tail, ":")
			if name == "timeout" {
				msg = "invalid value " + value + " for option " + optionName(name) +
					": needs a unit, such as 30s or 2m"
			} else {
				msg = "invalid value " + value + " for option " + optionName(name) + ":" + tail
			}
		}
	}
	return fail("%s. See: whynot help %s", msg, fs.Name())
}
