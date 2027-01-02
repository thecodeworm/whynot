package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Factor is one difference that whynot can switch on or off.
type Factor struct {
	Hidden bool   // its value is a secret, whatever it looks like
	Kind   string // env, cwd, umask, nofile, tty, command
	Name   string
	Good   *string // nil means not set
	Bad    *string
	Add    []string // for PATH: only these folders are needed
	Front  bool     // for PATH: they must come first
	Drop   []string // for PATH: only these folders are in the way
	apply  func(*Context)
	from   [2]string // the systems Good and Bad were recorded on
}

// dirs splits both sides of a difference in PATH.
func (f Factor) dirs() (good, bad []string) {
	return splitPathOf(f.from[0], *f.Good), splitPathOf(f.from[1], *f.Bad)
}

// Report is what an explanation found.
type Report struct {
	Total     int
	Factors   []Factor // everything that could be tested
	Untested  []string // differences that could not be recreated here
	Causes    []Factor
	Runs      int
	Failure   Result
	Status    string // found, good-fails, bad-passes, flaky, stopped, limit, listed, same
	Detail    string
	Fixed     Context
	BadPlace  string
	Unchecked []string // hidden in both recordings, so never compared
	Notes     []string // extra help that goes with the answer
	Script    string   // the shell script, when it fails everywhere
	Odd       []string // characters in it that a shell does not expect
	Cut       *cronCut // set when cron would not run the whole command
	About     []string // how the failing setup was made, when that is not certain
	Failed    Context  // the setup that Failure comes from
}

// hiddenValue stands in for a secret that was not saved and is not set here.
const hiddenValue = "hidden-by-whynot"

func ptr(s string) *string { return &s }

func same(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func ttyText(t [3]bool) string {
	var on []string
	for i, n := range []string{"input", "output", "errors"} {
		if t[i] {
			on = append(on, n)
		}
	}
	if len(on) == 0 {
		return "no terminal"
	}
	return "terminal for " + strings.Join(on, ", ")
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// missingPaths reports whether a value names a full path that is not on this machine.
func missingPaths(v string) bool {
	for _, p := range splitPath(v) {
		if filepath.IsAbs(p) {
			if _, err := os.Stat(p); err != nil {
				return true
			}
		}
	}
	return false
}

// compare lines up two recordings. It returns the two contexts to run, which
// have had hidden values and machine-specific values filled in from here.
//
// With raw set, nothing is replaced, for showing differences without running.
func compare(good, bad Snapshot, host string, now map[string]string, raw bool) (g, b Context, factors []Factor, untested, unchecked []string) {
	good, bad, now = sameNames(good, bad, now)
	g, b = good.Context.clone(), bad.Context.clone()
	differentHost := good.Host != bad.Host || good.OS != bad.OS
	adjustForHost := !raw && differentHost
	localIsBad := adjustForHost && bad.Host == host

	// Hidden values are not stored. Use the ones from the current environment.
	fill := func(name string, c *Context) bool {
		v, ok := now[name]
		if !ok {
			v = hiddenValue
		}
		c.Env[name] = v
		return ok
	}
	for _, n := range good.Redacted {
		inBad := has(bad.Redacted, n)
		if _, plain := bad.Context.Env[n]; inBad || plain {
			unchecked = append(unchecked, n)
		}
		if !fill(n, &g) && !raw {
			untested = append(untested, fmt.Sprintf("%s: its hidden value is not set in this shell, so it was tested with a fake one", n))
		}
		if inBad {
			b.Env[n] = g.Env[n]
		}
	}
	for _, n := range bad.Redacted {
		if !has(good.Redacted, n) {
			fill(n, &b)
			if v, plain := g.Env[n]; plain {
				b.Env[n] = v
				unchecked = append(unchecked, n)
			}
		}
	}

	if gz, bz := g.zone(), b.zone(); gz != "" && bz != "" && gz != bz {
		g.Env["TZ"], b.Env["TZ"] = gz, bz
	}

	names := map[string]bool{}
	for k := range g.Env {
		names[k] = true
	}
	for k := range b.Env {
		names[k] = true
	}
	sorted := make([]string, 0, len(names))
	for k := range names {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	secret := secretVars(g.Env, b.Env)
	for _, k := range sorted {
		var gv, bv *string
		if v, ok := g.Env[k]; ok {
			gv = ptr(v)
		}
		if v, ok := b.Env[k]; ok {
			bv = ptr(v)
		}
		if same(gv, bv) {
			continue
		}
		if adjustForHost {
			identity := k == "HOME" || k == "USER" || k == "LOGNAME" || k == "HOSTNAME" || (good.OS == "windows" && windowsAccount.MatchString(k))
			if identity || (gv != nil && missingPaths(*gv)) || (bv != nil && missingPaths(*bv)) {
				keep, set := gv, &b
				if localIsBad {
					keep, set = bv, &g
				}
				if keep == nil {
					delete(set.Env, k)
				} else {
					set.Env[k] = *keep
				}
				if !identity {
					untested = append(untested, k+": points at folders that only exist on the other machine")
				}
				continue
			}
		}
		hidden := secret[k] || has(good.Redacted, k) || has(bad.Redacted, k)
		factors = append(factors, Factor{Kind: "env", Name: k, Good: gv, Bad: bv, Hidden: hidden, from: [2]string{good.OS, bad.OS}, apply: func(c *Context) {
			if gv == nil {
				delete(c.Env, k)
			} else {
				c.Env[k] = *gv
			}
		}})
	}

	if g.Cwd != b.Cwd {
		_, ge := os.Stat(g.Cwd)
		_, be := os.Stat(b.Cwd)
		if !raw && (ge != nil || be != nil) {
			untested = append(untested, fmt.Sprintf("folder: %s vs %s (not both on this machine)", g.Cwd, b.Cwd))
			if ge != nil {
				g.Cwd = b.Cwd
			} else {
				b.Cwd = g.Cwd
			}
		} else {
			v := g.Cwd
			factors = append(factors, Factor{Kind: "cwd", Name: "folder", Good: ptr(g.Cwd), Bad: ptr(b.Cwd), apply: func(c *Context) { c.Cwd = v }})
		}
	}
	if g.command() != b.command() {
		argv, script := g.Argv, g.Script
		factors = append(factors, Factor{Kind: "command", Name: "command", Good: ptr(g.command()), Bad: ptr(b.command()), apply: func(c *Context) { c.Argv, c.Script = argv, script }})
	}
	if !raw && !hasTerminals {
		if g.TTY != b.TTY {
			untested = append(untested, fmt.Sprintf("terminal: %s vs %s (a test run has none on Windows yet)", ttyText(g.TTY), ttyText(b.TTY)))
		}
		g.TTY, b.TTY = [3]bool{}, [3]bool{}
	}
	if g.TTY != b.TTY {
		v := g.TTY
		factors = append(factors, Factor{Kind: "tty", Name: "terminal", Good: ptr(ttyText(g.TTY)), Bad: ptr(ttyText(b.TTY)), apply: func(c *Context) { c.TTY = v }})
	}
	if good.OS == "windows" { // which has no umask and no open-file limit
		g.Umask, g.NoFile = b.Umask, b.NoFile
	} else if bad.OS == "windows" {
		b.Umask, b.NoFile = g.Umask, g.NoFile
	}
	if g.Umask != b.Umask {
		v := g.Umask
		factors = append(factors, Factor{Kind: "umask", Name: "umask", Good: ptr(fmt.Sprintf("%03o", g.Umask)), Bad: ptr(fmt.Sprintf("%03o", b.Umask)), apply: func(c *Context) { c.Umask = v }})
	}
	if !raw {
		canG, canB := canOpen(g.NoFile), canOpen(b.NoFile)
		most := func() string { return fmt.Sprintf("(this shell may set at most %s)", mostFiles()) }
		switch {
		case g.NoFile == b.NoFile && g.NoFile != 0 && !canG:
			untested = append(untested, fmt.Sprintf("open-file limit: both had %s %s", limitText(g.NoFile), most()))
		case g.NoFile != b.NoFile && (!canG || !canB):
			untested = append(untested, fmt.Sprintf("open-file limit: %s vs %s %s", limitText(g.NoFile), limitText(b.NoFile), most()))
			if canB {
				g.NoFile = b.NoFile
			} else {
				b.NoFile = g.NoFile
			}
		}
	}
	if g.NoFile != b.NoFile {
		v := g.NoFile
		factors = append(factors, Factor{Kind: "nofile", Name: "open-file limit", Good: ptr(limitText(g.NoFile)), Bad: ptr(limitText(b.NoFile)), apply: func(c *Context) { c.NoFile = v }})
	}
	for _, spec := range resourceSpecs {
		gl, bl := spec.get(g.Limits), spec.get(b.Limits)
		if gl == nil || bl == nil {
			continue
		}
		if !raw {
			canG, maxStr := canSetResource(spec, gl)
			canB, _ := canSetResource(spec, bl)
			most := func() string { return fmt.Sprintf("(this system may set at most %s)", maxStr) }
			switch {
			case sameLimit(gl, bl) && !canG:
				untested = append(untested, fmt.Sprintf("%s: both had %s %s", spec.name, formatLimit(spec, gl), most()))
			case !sameLimit(gl, bl) && (!canG || !canB):
				untested = append(untested, fmt.Sprintf("%s: %s vs %s %s", spec.name, formatLimit(spec, gl), formatLimit(spec, bl), most()))
				if canB {
					spec.set(&g.Limits, bl.clone())
				} else {
					spec.set(&b.Limits, gl.clone())
				}
			}
		}
		gl, bl = spec.get(g.Limits), spec.get(b.Limits)
		if !sameLimit(gl, bl) {
			s := spec
			v := gl.clone()
			factors = append(factors, Factor{
				Kind: s.kind, Name: s.name,
				Good: ptr(formatLimit(s, gl)), Bad: ptr(formatLimit(s, bl)),
				apply: func(c *Context) { s.set(&c.Limits, v.clone()) },
			})
		}
	}

	if differentHost || good.Arch != bad.Arch {
		untested = append(untested, fmt.Sprintf("machine: %s (%s/%s) vs %s (%s/%s)", good.Host, good.OS, good.Arch, bad.Host, bad.OS, bad.Arch))
	}
	if !adjustForHost {
		if good.UID != bad.UID {
			untested = append(untested, fmt.Sprintf("user: uid %d vs uid %d", good.UID, bad.UID))
		} else if fmt.Sprint(good.Groups) != fmt.Sprint(bad.Groups) {
			untested = append(untested, fmt.Sprintf("groups: %v vs %v", good.Groups, bad.Groups))
		}
	}
	if good.Program != bad.Program && filepath.Base(good.Program) == filepath.Base(bad.Program) && adjustForHost {
		untested = append(untested, fmt.Sprintf("program: %s vs %s", good.Program, bad.Program))
	}
	return
}

// Variables that name the account or the machine on Windows.
var windowsAccount = regexp.MustCompile(`(?i)^(USERNAME|USERDOMAIN(_ROAMINGPROFILE)?|USERPROFILE|HOMEDRIVE|HOMEPATH|COMPUTERNAME|LOGONSERVER)$`)

// sameNames gives each variable one name in two recordings from Windows, which
// ignores case: PowerShell has SystemRoot where Git Bash has SYSTEMROOT.
func sameNames(good, bad Snapshot, now map[string]string) (Snapshot, Snapshot, map[string]string) {
	if good.OS != "windows" || bad.OS != "windows" {
		return good, bad, now
	}
	first := map[string]string{}
	name := func(k string) string {
		if _, ok := first[strings.ToUpper(k)]; !ok {
			first[strings.ToUpper(k)] = k
		}
		return first[strings.ToUpper(k)]
	}
	vars := func(env map[string]string) map[string]string {
		out := make(map[string]string, len(env))
		for _, k := range slices.Sorted(maps.Keys(env)) {
			out[name(k)] = env[k]
		}
		return out
	}
	names := func(list []string) []string {
		out := make([]string, len(list))
		for i, k := range list {
			out[i] = name(k)
		}
		return out
	}
	good.Context.Env, good.Redacted = vars(good.Context.Env), names(good.Redacted)
	bad.Context.Env, bad.Redacted = vars(bad.Context.Env), names(bad.Redacted)
	return good, bad, vars(now)
}

// ddmin shrinks a set that passes to a smaller one that still passes and that
// stops passing if any single item is removed (delta debugging, Zeller).
//
// It never tries a set twice: it remembers the ones that failed, and one that
// passes becomes the set to shrink. That memory lasts for one search, so every
// run in confirm is real.
func ddmin[T any](items []T, passes func([]T) bool) []T {
	set := make([]int, len(items)) // positions, because two items can look alike
	for i := range set {
		set[i] = i
	}
	pick := func(at []int) (picked []T) {
		for _, i := range at {
			picked = append(picked, items[i])
		}
		return
	}
	failed := map[string]bool{}
	try := func(at []int) bool {
		key := fmt.Sprint(at)
		failed[key] = failed[key] || !passes(pick(at))
		return !failed[key]
	}
	n := 2
	for len(set) >= 2 {
		size := (len(set) + n - 1) / n
		shrunk := false
		for i := 0; i < len(set) && !shrunk; i += size {
			part := append([]int(nil), set[i:min(i+size, len(set))]...)
			if len(part) < len(set) && try(part) {
				set, n, shrunk = part, 2, true
			}
		}
		for i := 0; i < len(set) && !shrunk && n > 2; i += size {
			rest := append(append([]int(nil), set[:i]...), set[min(i+size, len(set)):]...)
			if try(rest) {
				set, n, shrunk = rest, max(n-1, 2), true
			}
		}
		if !shrunk {
			if n >= len(set) {
				break
			}
			n = min(n*2, len(set))
		}
	}
	return pick(set)
}

func withFactors(base Context, fs []Factor) Context {
	c := base.clone()
	for _, f := range fs {
		f.apply(&c)
	}
	return c
}

type experiment struct {
	ctx      context.Context
	timeout  time.Duration
	input    []string
	stdin    []byte
	maxRuns  int
	runs     int
	stopped  string
	progress func(int)
}

func (e *experiment) run(c Context) Result {
	if e.stopped != "" {
		return Result{Code: 1, Problem: e.stopped}
	}
	if e.runs >= e.maxRuns {
		e.stopped = "limit"
		return Result{Code: 1, Problem: "limit"}
	}
	e.runs++
	if e.progress != nil {
		e.progress(e.runs)
	}
	r := replay(e.ctx, c, e.timeout, e.input, e.stdin)
	if e.ctx.Err() != nil {
		e.stopped = "stopped"
	}
	return r
}

func explain(e *experiment, good, bad Snapshot, host string, now map[string]string) Report {
	g, b, factors, untested, unchecked := compare(good, bad, host, now, false)
	rep := Report{Total: len(factors) + len(untested), Factors: factors, Untested: untested, Unchecked: unchecked, BadPlace: bad.Place}
	end := func(status, detail string) Report {
		rep.Runs = e.runs
		rep.Status, rep.Detail = status, detail
		// What was typed can be a password, and a terminal shows it again.
		private := secretsOf(g.Env, b.Env)
		for _, typed := range e.input {
			private = append(private, strings.Split(typed, "\n")...)
		}
		if len(e.stdin) > 0 {
			private = append(private, strings.Split(string(e.stdin), "\n")...)
		}
		rep.Failure.Output = hideText(rep.Failure.Output, private)
		if e.stopped != "" {
			rep.Status = e.stopped
		}
		return rep
	}
	if len(factors) == 0 && bad.ExitCode != 0 {
		return end("same", "")
	}

	// First prove both sides behave here the way they were recorded.
	r := e.run(g)
	if !r.passed() {
		rep.Failure, rep.Failed = r, g
		if !r.TimedOut {
			rep.Script, rep.Odd = checkScript(g)
		}
		if r.TimedOut && g.TTY[0] && asksQuestion(r.Output) {
			return end("needs-input", "")
		}
		return end("good-fails", r.Problem)
	}
	if len(factors) == 0 { // there is no other setup to run it in
		return end("same", "")
	}
	rep.Failure, rep.Failed = e.run(b), b
	if rep.Failure.passed() {
		return end("bad-passes", "")
	}
	if rep.Failure.Problem != "" {
		return end("bad-unusable", rep.Failure.Problem)
	}
	// Good and bad can differ in ways no factor covers only if compare has a bug,
	// but check rather than assume.
	if !e.run(withFactors(b, factors)).passed() {
		return end("flaky", "")
	}

	causes := ddmin(factors, func(fs []Factor) bool { return e.run(withFactors(b, fs)).passed() })
	if e.stopped != "" {
		return end(e.stopped, "")
	}
	for i := range causes {
		if causes[i].Kind == "env" && causes[i].Name == "PATH" && causes[i].Good != nil {
			causes[i] = narrowPath(e, b, causes, i)
		}
	}

	fixed := withFactors(b, causes)
	if !confirm(e, fixed, b) {
		return end("flaky", "")
	}
	rep.Causes, rep.Fixed = causes, fixed
	rep.Notes = notes(causes, rep.Failure, g, bad.Place, good.Host == host)
	return end("found", "")
}

// confirm runs the fixed and the broken setup again, so that a command that
// fails at random does not get a confident answer. A command that passes half of
// the time gets through one pair by luck in 1 of 4 cases, and any other in fewer.
// Four pairs make that 1 in 256, on top of the luck it took to get this far.
//
// The order is not simply one after the other, or a command that passes every
// second time would always fit. A quick command gets four pairs more, in the
// opposite order.
func confirm(e *experiment, fixed, broken Context) bool {
	const order = "FBBFBFFB"
	pairs := func(first byte) bool {
		for i := range len(order) {
			c, want := broken, false
			if order[i] == first {
				c, want = fixed, true
			}
			if e.run(c).passed() != want || e.stopped != "" {
				return false
			}
		}
		return true
	}
	start := time.Now()
	if !pairs('F') {
		return false
	}
	quick := time.Since(start) < 2*time.Second
	return !quick || e.runs+len(order) > e.maxRuns || pairs('B')
}

// narrowPath turns "PATH is different" into the exact folders that matter.
func narrowPath(e *experiment, bad Context, causes []Factor, i int) Factor {
	f := causes[i]
	badPath := searchPath(bad.Env)
	have := splitPath(badPath)
	// Remove broken folders ($HOME, ${HOME}, $PATH, ~) from the failing PATH before building extra.
	// These are not expanded by cron and should not appear in the suggested PATH.
	have = slices.DeleteFunc(have, hasBrokenPathPrefix)
	good := splitPath(*f.Good)
	var missing, extra []string
	for _, d := range good { // "" is the current folder
		if !has(have, d) && !has(missing, d) {
			missing = append(missing, d)
		}
	}
	for _, d := range have {
		if !has(good, d) && !has(extra, d) {
			extra = append(extra, d)
		}
	}
	set := func(n Factor, dirs []string) Factor {
		v := joinPath(dirs)
		n.apply = func(c *Context) { c.Env["PATH"] = v }
		return n
	}
	try := func(dirs []string, front bool) Factor {
		n := f
		n.Add, n.Front = dirs, front
		parts := append(append([]string(nil), have...), dirs...)
		if front {
			parts = append(append([]string(nil), dirs...), have...)
		}
		if badPath == "" {
			parts = dirs
		}
		return set(n, parts)
	}
	without := func(dirs []string) Factor {
		n := f
		n.Drop = dirs
		return set(n, slices.DeleteFunc(append([]string(nil), have...), func(d string) bool { return has(dirs, d) }))
	}
	passes := func(n Factor) bool {
		cs := append([]Factor(nil), causes...)
		cs[i] = n
		return e.run(withFactors(bad, cs)).passed()
	}
	for _, front := range []bool{false, true} {
		if len(missing) > 0 && passes(try(missing, front)) {
			return try(ddmin(missing, func(d []string) bool { return passes(try(d, front)) }), front)
		}
	}
	if len(extra) > 0 && len(extra) < len(have) && passes(without(extra)) {
		return without(ddmin(extra, func(d []string) bool { return passes(without(d)) }))
	}
	return f
}

var nodeSpawn = regexp.MustCompile(`Error: spawn ([\w.+-]+) ENOENT(?:\s|$)`)

var notFound = []*regexp.Regexp{
	nodeSpawn,
	regexp.MustCompile(`['"‘]([\w.+-]+)['"’] is not recognized as an internal or external command`),
	regexp.MustCompile(`The term ['"‘]([\w.+-]+)['"’] is not recognized as (?:the|a) name of a cmdlet`),
	regexp.MustCompile(`fish: Unknown command: ([\w.+-]+)`),
	regexp.MustCompile(`command not found: ([\w.+-]+)`),
	regexp.MustCompile(`([\w.+-]+): (?:command )?not found`),
	regexp.MustCompile(`env: ['"‘]?([\w.+-]+)['"’]?: No such file`),
	regexp.MustCompile(`\b(?:timeout|nohup): failed to run command ['"‘]([\w.+-]+)['"’]: No such file or directory`),
	regexp.MustCompile(`(?m)^(?:make(?:\[\d+\])?|xargs): ([\w.+-]+): No such file or directory`),
	regexp.MustCompile(`No such file or directory: '([\w.+-]+)'`),
	regexp.MustCompile(`exec: "([\w.+-]+)": executable file not found`),
}

// lostProgram names the program the failing run could not find, but only if
// the fixed context really does provide it.
func lostProgram(output string, fixed Context) string {
	for _, re := range notFound {
		for _, m := range re.FindAllStringSubmatch(output, -1) {
			if _, err := lookPath(m[1], fixed); err == nil {
				return m[1]
			}
		}
	}
	return ""
}
