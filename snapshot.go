package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

// Context is everything whynot can recreate when it runs a command again.
type Context struct {
	Argv   []string          `json:"argv,omitempty"`
	Script string            `json:"script,omitempty"` // set by -c, run with $SHELL
	Cwd    string            `json:"cwd"`
	Env    map[string]string `json:"env"`
	Umask  int               `json:"umask"`
	NoFile uint64            `json:"nofile,omitempty"` // 0 means unlimited or unknown
	TTY    [3]bool           `json:"tty"`
	Zone   string            `json:"zone,omitempty"` // the system time zone, used when TZ is not set
}

// Snapshot is one recorded run.
type Snapshot struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Time       time.Time `json:"time"`
	Context    Context   `json:"context"`
	Redacted   []string  `json:"redacted,omitempty"`
	Place      string    `json:"place"`
	Host       string    `json:"host"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	UID        int       `json:"uid"`
	Groups     []int     `json:"groups,omitempty"`
	Program    string    `json:"program,omitempty"`
	ExitCode   int       `json:"exit_code"`
	DurationMS int64     `json:"duration_ms"`
	Stderr     string    `json:"stderr,omitempty"`
}

func (c Context) clone() Context {
	n := c
	n.Argv = append([]string(nil), c.Argv...)
	n.Env = make(map[string]string, len(c.Env))
	for k, v := range c.Env {
		n.Env[k] = v
	}
	return n
}

func (c Context) command() string {
	if c.Script != "" {
		return c.Script
	}
	q := make([]string, len(c.Argv))
	for i, a := range c.Argv {
		q[i] = shellQuote(a)
	}
	return strings.Join(q, " ")
}

// Variables the shell updates by itself, so they are never a useful answer.
var noisyVars = map[string]bool{"_": true, "SHLVL": true, "PWD": true, "OLDPWD": true}

// plainName says if a variable name is safe to print, wherever it came from.
func plainName(k string) bool {
	return k != "" && clean(k, len(k)) == k && !strings.Contains(k, "=")
}

func currentEnv() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !plainName(k) || noisyVars[k] || strings.HasPrefix(k, "WHYNOT_") {
			continue
		}
		env[k] = v
	}
	return env
}

// probeLimits asks a child shell, because the Go runtime raises its own
// open-file limit at startup and only children see the original.
func probeLimits() (umask int, nofile uint64) {
	umask = 0o022
	cmd := exec.Command("/bin/sh", "-c", "umask; ulimit -Sn")
	cmd.Dir = "/"
	out, err := cmd.Output()
	if err != nil {
		return
	}
	f := strings.Fields(string(out))
	if len(f) > 0 {
		if n, err := strconv.ParseInt(f[0], 8, 32); err == nil {
			umask = int(n)
		}
	}
	if len(f) > 1 {
		nofile, _ = strconv.ParseUint(f[1], 10, 64)
	}
	return
}

func capture(argv []string, script string) (Snapshot, error) {
	cwd, err := os.Getwd()
	if err != nil {
		// The folder can be deleted while a shell is still in it.
		if cwd = os.Getenv("PWD"); !filepath.IsAbs(cwd) {
			return Snapshot{}, fmt.Errorf("cannot read the current folder: %w", err)
		}
	}
	env := currentEnv()
	umask, nofile := probeLimits()
	host, _ := os.Hostname()
	groups, _ := os.Getgroups()
	sort.Ints(groups)
	id := make([]byte, 3)
	_, _ = rand.Read(id)
	now := time.Now()
	s := Snapshot{
		Version: 1,
		ID:      now.Format("20060102-150405-") + hex.EncodeToString(id),
		Time:    now,
		Context: Context{
			Argv: argv, Script: script, Cwd: cwd, Env: env, Umask: umask, NoFile: nofile,
			TTY:  [3]bool{term.IsTerminal(0), term.IsTerminal(1), term.IsTerminal(2)},
			Zone: systemZone(),
		},
		Place: detectPlace(env), Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH,
		UID: os.Getuid(), Groups: groups,
	}
	if len(argv) > 0 || script != "" {
		s.Program, _ = resolve(s.Context)
	}
	return s, nil
}

func detectPlace(env map[string]string) string {
	switch {
	case env["GITHUB_ACTIONS"] == "true":
		return "github"
	case env["CI"] != "" && env["CI"] != "false":
		return "ci"
	case hasParent("cron", "crond"):
		return "cron"
	case !term.IsTerminal(0) && (env["SSH_CONNECTION"] != "" || hasParent("su", "sudo", "runuser")):
		return "ssh"
	case env["INVOCATION_ID"] != "" && !term.IsTerminal(0):
		return "systemd"
	case term.IsTerminal(0):
		return "terminal"
	}
	return "other"
}

// hasParent walks up the process tree, since cron starts a shell first.
func hasParent(names ...string) bool {
	pid := os.Getppid()
	for i := 0; i < 5 && pid > 1; i++ {
		parent, name, ok := process(pid)
		if !ok {
			return false
		}
		if name = strings.ToLower(filepath.Base(name)); has(names, name) {
			return true
		}
		pid = parent
	}
	return false
}

func process(pid int) (parent int, name string, ok bool) {
	// Small Linux systems have no ps, or one without -p, so read /proc there.
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		s := string(b)
		open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if open < 0 || end < open {
			return 0, "", false
		}
		f := strings.Fields(s[end+1:])
		if len(f) < 2 {
			return 0, "", false
		}
		parent, err = strconv.Atoi(f[1])
		return parent, s[open+1 : end], err == nil
	}
	cmd := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid))
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	f := strings.Fields(string(out))
	if err != nil || len(f) < 2 {
		return 0, "", false
	}
	parent, err = strconv.Atoi(f[0])
	return parent, f[1], err == nil
}

// systemZone reads the machine's time zone. Most people never set TZ, so
// comparing that variable alone would miss a laptop vs. a UTC server.
func systemZone() string {
	if p, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if _, z, ok := strings.Cut(p, "zoneinfo/"); ok {
			return plainZone(z)
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil && len(b) > 0 {
		return plainZone(strings.TrimSpace(string(b)))
	}
	if _, err := os.Stat("/etc/localtime"); err != nil {
		return "UTC" // what the C library uses when nothing is configured
	}
	return ""
}

func plainZone(z string) string {
	switch z {
	case "Etc/UTC", "Etc/UCT", "UCT", "Zulu", "Etc/Zulu", "Universal", "Etc/Universal":
		return "UTC"
	}
	return z
}

func (c Context) zone() string {
	if z := c.Env["TZ"]; z != "" {
		return plainZone(z)
	}
	return c.Zone
}

// ---- storage ----

func storeDir() (string, error) {
	if d := os.Getenv("WHYNOT_DIR"); d != "" {
		return d, nil
	}
	// Prefer the account's real home: $HOME is often one of the things that differs.
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return filepath.Join(u.HomeDir, ".whynot"), nil
	}
	h, err := os.UserHomeDir()
	return filepath.Join(h, ".whynot"), err
}

func (s Snapshot) save(path string) (string, error) {
	if path == "" {
		d, err := storeDir()
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
		path = filepath.Join(d, s.ID+".json")
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// A file that already existed keeps its old permissions, so set them again.
	if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
		if err := f.Chmod(0o600); err != nil {
			return "", err
		}
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		return "", err
	}
	return path, f.Close()
}

func loadFile(path string) (Snapshot, error) {
	var s Snapshot
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s is not a whynot recording: %w", path, err)
	}
	if s.Version != 1 {
		return s, fmt.Errorf("%s is not a recording this version of whynot can read", path)
	}
	if s.Context.Env == nil {
		s.Context.Env = map[string]string{}
	}
	for k := range s.Context.Env {
		if !plainName(k) {
			return s, fmt.Errorf("%s has a variable with a strange name, so whynot does not trust it", path)
		}
	}
	for _, k := range s.Redacted {
		if !plainName(k) {
			return s, fmt.Errorf("%s has a variable with a strange name, so whynot does not trust it", path)
		}
	}
	return s, nil
}

// load accepts a file path or the id of a stored recording.
func load(ref string) (Snapshot, error) {
	s, err := loadFile(ref)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	d, derr := storeDir()
	if derr != nil {
		return s, derr
	}
	if s, err = loadFile(filepath.Join(d, filepath.Base(ref)+".json")); err != nil {
		return s, fmt.Errorf("no recording called %q", ref)
	}
	return s, nil
}

// recordings lists the files in the store. Glob would misread a folder with
// a name like "a[b".
func recordings(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && filepath.Ext(e.Name()) == ".json" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// openRegular opens a normal file. Opening a named pipe would wait forever.
func openRegular(path string) (*os.File, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a normal file", path)
	}
	return os.Open(path)
}

// loadAll returns stored recordings, newest first.
func loadAll() ([]Snapshot, error) {
	d, err := storeDir()
	if err != nil {
		return nil, err
	}
	var all []Snapshot
	for _, f := range recordings(d) {
		if s, err := loadFile(f); err == nil {
			all = append(all, s)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Time.After(all[j].Time) })
	return all, nil
}
