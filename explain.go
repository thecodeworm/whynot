package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	apply  func(*Context)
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
	Failed    Context  // the setup that Failure comes from
	Script    string   // the shell script, when it fails everywhere
	Odd       []string // characters in it that a shell does not expect
	Cut       *cronCut // set when cron would not run the whole command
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
	for _, p := range strings.Split(v, ":") {
		if strings.HasPrefix(p, "/") {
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
	g, b = good.Context.clone(), bad.Context.clone()
	otherMachine := !raw && (good.Host != bad.Host || good.OS != bad.OS)
	localIsBad := otherMachine && bad.Host == host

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
		if otherMachine {
			identity := k == "HOME" || k == "USER" || k == "LOGNAME" || k == "HOSTNAME"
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
		factors = append(factors, Factor{Kind: "env", Name: k, Good: gv, Bad: bv, Hidden: hidden, apply: func(c *Context) {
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
	if g.TTY != b.TTY {
		v := g.TTY
		factors = append(factors, Factor{Kind: "tty", Name: "terminal", Good: ptr(ttyText(g.TTY)), Bad: ptr(ttyText(b.TTY)), apply: func(c *Context) { c.TTY = v }})
	}
	if g.Umask != b.Umask {
		v := g.Umask
		factors = append(factors, Factor{Kind: "umask", Name: "umask", Good: ptr(fmt.Sprintf("%03o", g.Umask)), Bad: ptr(fmt.Sprintf("%03o", b.Umask)), apply: func(c *Context) { c.Umask = v }})
	}
	if g.NoFile != b.NoFile {
		text := func(n uint64) *string {
			if n == 0 {
				return ptr("unlimited")
			}
			return ptr(strconv.FormatUint(n, 10))
		}
		v := g.NoFile
		factors = append(factors, Factor{Kind: "nofile", Name: "open-file limit", Good: text(g.NoFile), Bad: text(b.NoFile), apply: func(c *Context) { c.NoFile = v }})
	}

	if otherMachine {
		untested = append(untested, fmt.Sprintf("machine: %s (%s/%s) vs %s (%s/%s)", good.Host, good.OS, good.Arch, bad.Host, bad.OS, bad.Arch))
	} else {
		if good.UID != bad.UID {
			untested = append(untested, fmt.Sprintf("user: uid %d vs uid %d", good.UID, bad.UID))
		} else if fmt.Sprint(good.Groups) != fmt.Sprint(bad.Groups) {
			untested = append(untested, fmt.Sprintf("groups: %v vs %v", good.Groups, bad.Groups))
		}
	}
	if good.Program != bad.Program && filepath.Base(good.Program) == filepath.Base(bad.Program) && otherMachine {
		untested = append(untested, fmt.Sprintf("program: %s vs %s", good.Program, bad.Program))
	}
	return
}

// ddmin shrinks a set that passes to a smaller one that still passes and that
// stops passing if any single item is removed (delta debugging, Zeller).
func ddmin[T any](set []T, passes func([]T) bool) []T {
	n := 2
	for len(set) >= 2 {
		size := (len(set) + n - 1) / n
		shrunk := false
		for i := 0; i < len(set) && !shrunk; i += size {
			part := append([]T(nil), set[i:min(i+size, len(set))]...)
			if len(part) < len(set) && passes(part) {
				set, n, shrunk = part, 2, true
			}
		}
		for i := 0; i < len(set) && !shrunk && n > 2; i += size {
			rest := append(append([]T(nil), set[:i]...), set[min(i+size, len(set)):]...)
			if passes(rest) {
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
	return set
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
	r := replay(e.ctx, c, e.timeout, e.input)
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
		rep.Failure.Output = hideText(rep.Failure.Output, private)
		if e.stopped != "" {
			rep.Status = e.stopped
		}
		return rep
	}
	if len(factors) == 0 {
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

	// Run both sides once more, so a flaky command does not get a confident answer.
	fixed := withFactors(b, causes)
	if !e.run(fixed).passed() || e.run(b).passed() {
		return end("flaky", "")
	}
	rep.Causes, rep.Fixed = causes, fixed
	rep.Notes = notes(causes, rep.Failure, g, bad.Place, good.Host == host)
	return end("found", "")
}

// narrowPath turns "PATH is different" into the exact folders that matter.
func narrowPath(e *experiment, bad Context, causes []Factor, i int) Factor {
	f := causes[i]
	badPath := ""
	if f.Bad != nil {
		badPath = *f.Bad
	}
	have := strings.Split(badPath, ":")
	var missing []string
	for _, d := range strings.Split(*f.Good, ":") {
		if d != "" && !has(have, d) && !has(missing, d) {
			missing = append(missing, d)
		}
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
		v := strings.Join(parts, ":")
		n.apply = func(c *Context) { c.Env["PATH"] = v }
		return n
	}
	passes := func(dirs []string, front bool) bool {
		cs := append([]Factor(nil), causes...)
		cs[i] = try(dirs, front)
		return e.run(withFactors(bad, cs)).passed()
	}
	// When the same folders are present in another order, moving them forward is the fix.
	candidates := [][]string{missing}
	if len(missing) == 0 {
		candidates = nil
	}
	for _, front := range []bool{false, true} {
		for _, dirs := range candidates {
			if passes(dirs, front) {
				return try(ddmin(dirs, func(d []string) bool { return passes(d, front) }), front)
			}
		}
	}
	return f
}

var nodeSpawn = regexp.MustCompile(`Error: spawn ([\w.+-]+) ENOENT(?:\s|$)`)

var notFound = []*regexp.Regexp{
	nodeSpawn,
	regexp.MustCompile(`fish: Unknown command: ([\w.+-]+)`),
	regexp.MustCompile(`command not found: ([\w.+-]+)`),
	regexp.MustCompile(`([\w.+-]+): (?:command )?not found`),
	regexp.MustCompile(`env: ['"‘]?([\w.+-]+)['"’]?: No such file`),
	regexp.MustCompile(`No such file or directory: '([\w.+-]+)'`),
	regexp.MustCompile(`exec: "([\w.+-]+)": executable file not found`),
}

// lostProgram names the program the failing run could not find, but only if
// the fixed context really does provide it.
func lostProgram(output string, fixed Context) string {
	for _, re := range notFound {
		for _, m := range re.FindAllStringSubmatch(output, -1) {
			if _, err := lookPath(m[1], fixed.Env["PATH"], fixed.Cwd); err == nil {
				return m[1]
			}
		}
	}
	return ""
}
