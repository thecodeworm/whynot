package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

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
	Limits Limits            `json:"limits,omitempty"`
	TTY    [3]bool           `json:"tty"`
	Zone   string            `json:"zone,omitempty"` // the system time zone, used when TZ is not set

	// JSON holds only UTF-8, so text that is not is also here, byte for byte.
	// The names are cwd, script, argv.0 and env.NAME.
	Raw map[string][]byte `json:"raw,omitempty"`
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

	fromFile bool // a file someone named, not one from whynot's own folder
}

func (c Context) clone() Context {
	n := c
	n.Argv = append([]string(nil), c.Argv...)
	n.Env = make(map[string]string, len(c.Env))
	for k, v := range c.Env {
		n.Env[k] = v
	}
	n.Limits = c.Limits.clone()
	return n
}

// texts calls f with each text a file name or a variable can be in. f returns
// the text to put in its place.
func (c *Context) texts(f func(name, value string) string) {
	c.Cwd, c.Script = f("cwd", c.Cwd), f("script", c.Script)
	for i, a := range c.Argv {
		c.Argv[i] = f(fmt.Sprintf("argv.%d", i), a)
	}
	for k, v := range c.Env {
		c.Env[k] = f("env."+k, v)
	}
}

// keepBytes notes the texts that JSON would change.
func (c *Context) keepBytes() {
	c.Raw = nil
	c.texts(func(name, v string) string {
		if !utf8.ValidString(v) {
			if c.Raw == nil {
				c.Raw = map[string][]byte{}
			}
			c.Raw[name] = []byte(v)
		}
		return v
	})
}

// restoreBytes puts them back. What a person can read in the file has to agree
// with it, or a recording could show one command and run another.
func (c *Context) restoreBytes() bool {
	used := 0
	c.texts(func(name, v string) string {
		if raw, ok := c.Raw[name]; ok && string([]rune(string(raw))) == v {
			used++
			return string(raw)
		}
		return v
	})
	ok := used == len(c.Raw)
	c.Raw = nil
	return ok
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
	limits := probeResourceLimits()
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
			Argv: argv, Script: script, Cwd: cwd, Env: env, Umask: umask, NoFile: nofile, Limits: limits,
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
	case !term.IsTerminal(0) && (env["SUDO_COMMAND"] != "" || hasParent("sudo")):
		return "sudo"
	case !term.IsTerminal(0) && (env["SSH_CONNECTION"] != "" || hasParent("su", "runuser")):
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
	if z, ok := c.Env["TZ"]; ok {
		if z == "" {
			return "UTC" // what an empty TZ means everywhere
		}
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
		closeToOthers(d)
		path = filepath.Join(d, s.ID+".json")
	}
	s.Context = s.Context.clone()
	s.Context.keepBytes()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	return path, writePrivate(path, append(escapeUnseen(b), '\n'))
}

// writePrivate writes a file that only its owner can read. It replaces a normal
// file in one step, so that a failure leaves the old one as it was.
func writePrivate(path string, b []byte) error {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return replaceFile(path, b, nil)
	}
	if err != nil {
		return err
	}
	// Open a link by its own name, never by where it leads: the system refuses
	// to follow one that someone planted in a shared folder such as /tmp.
	if !st.Mode().IsRegular() || strings.HasPrefix(path, "/dev/") || strings.HasPrefix(path, "/proc/") {
		return writeInto(path, b, 0)
	}
	// Replacing needs only the folder's permission. Ask for the file's too.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	st, err = f.Stat()
	f.Close()
	if err != nil {
		return err
	}
	err = replaceFile(path, b, st)
	for _, e := range []error{syscall.EACCES, syscall.EPERM, syscall.EROFS, syscall.EBUSY, syscall.EXDEV} {
		if errors.Is(err, e) { // the folder does not allow it, or the file is mounted by itself
			return writeInto(path, b, syscall.O_NOFOLLOW)
		}
	}
	return err
}

const unfinished = ".whynot-*.tmp"

// replaceFile writes a new file next to the old one, readable only by this
// account, and then swaps them. If anything fails, the old one is untouched.
// The new one belongs to whoever owned old, which matters when root saves.
func replaceFile(path string, b []byte, old os.FileInfo) error {
	f, err := os.CreateTemp(filepath.Dir(path), unfinished)
	if err != nil {
		return aboutFile(path, err)
	}
	err = f.Chmod(0o600)
	if old != nil && err == nil {
		sys := old.Sys().(*syscall.Stat_t)
		if e := f.Chown(int(sys.Uid), int(sys.Gid)); os.Geteuid() == 0 {
			err = e
		}
	}
	if err == nil {
		_, err = f.Write(b)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return aboutFile(path, err)
}

// aboutFile names the file the user knows about, not the temporary one.
func aboutFile(path string, err error) error {
	var link *os.LinkError
	var file *os.PathError
	switch {
	case errors.As(err, &link):
		err = link.Err
	case errors.As(err, &file):
		err = file.Err
	}
	if err == nil {
		return nil
	}
	return fmt.Errorf("cannot write %s: %w", path, err)
}

// writeInto writes to what is already there. It changes nothing until it knows
// that the file will be private.
func writeInto(path string, b []byte, flags int) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|flags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
		if err := f.Chmod(0o600); err != nil {
			return err
		}
		if err := f.Truncate(0); err != nil {
			return err
		}
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	return f.Close()
}

// mine says if a file belongs to this account.
func mine(st os.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Geteuid()
}

// closeToOthers makes the folder with recordings private, if it was made with
// open permissions. A folder that also holds other things is left alone:
// WHYNOT_DIR could be /tmp or a home folder.
func closeToOthers(dir string) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || !mine(st) || st.Mode().Perm()&0o077 == 0 || st.Mode()&os.ModeSticky != 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !ownName(e.Name()) && e.Name() != ".DS_Store" {
			return
		}
	}
	_ = os.Chmod(dir, 0o700)
}

var recordingName = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{6}\.json$`)

// ownName says if whynot gave a file its name.
func ownName(name string) bool {
	half, _ := filepath.Match(unfinished, name)
	return half || recordingName.MatchString(name)
}

func loadFile(path string) (Snapshot, error) {
	f, err := openInput(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	return read(f, path)
}

var errNotMine = errors.New("belongs to another account")

// loadStored reads a recording from whynot's folder. Others may be able to put
// a file there, and explain runs the command in it.
func loadStored(path string) (Snapshot, error) {
	f, err := openRegular(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !mine(st) {
		return Snapshot{}, fmt.Errorf("%s %w. If you trust it, give its full path", path, errNotMine)
	}
	return read(f, path)
}

func read(f *os.File, path string) (Snapshot, error) {
	var s Snapshot
	b, err := io.ReadAll(f)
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
	if !s.Context.restoreBytes() {
		return s, fmt.Errorf("%s does not agree with itself about a value, so whynot does not trust it", path)
	}
	return s, nil
}

// load accepts a file path or the id of a stored recording.
func load(ref string) (Snapshot, error) {
	s, err := loadFile(ref)
	s.fromFile = true
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	d, derr := storeDir()
	if derr != nil {
		return s, derr
	}
	if s, err = loadStored(filepath.Join(d, filepath.Base(ref)+".json")); errors.Is(err, errNotMine) {
		return s, err
	} else if err != nil {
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

// openInput opens a file that someone named. It also takes what a shell passes
// for <(command), which is a pipe that already has a writer.
func openInput(path string) (*os.File, error) {
	if strings.HasPrefix(path, "/dev/fd/") || strings.HasPrefix(path, "/proc/self/fd/") || path == "/dev/stdin" {
		return os.Open(path)
	}
	return openRegular(path)
}

// loadAll returns stored recordings, newest first.
func loadAll() ([]Snapshot, error) {
	d, err := storeDir()
	if err != nil {
		return nil, err
	}
	var all []Snapshot
	others := 0
	for _, f := range recordings(d) {
		s, err := loadStored(f)
		if err == nil {
			all = append(all, s)
		} else if errors.Is(err, errNotMine) {
			others++
		}
	}
	if others > 0 {
		fmt.Fprintf(os.Stderr, "whynot: left out %d recordings in %s that belong to another account\n", others, d)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Time.After(all[j].Time) })
	return all, nil
}
