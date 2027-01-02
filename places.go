package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

func (c Context) hasCommand() bool { return len(c.Argv) > 0 || c.Script != "" }

// bare is what every place starts from: an account, and nothing from the
// shell profile.
func bare(c Context, shell, path string) Context {
	n := c.clone()
	home := c.Env["HOME"]
	if home == "" {
		home = "/"
	}
	n.Env = map[string]string{"HOME": home, "SHELL": shell, "PATH": path}
	for _, k := range []string{"LOGNAME", "USER"} {
		if v := c.Env[k]; v != "" {
			n.Env[k] = v
		}
	}
	n.Cwd, n.TTY, n.Umask = home, [3]bool{}, 0o022
	return n
}

// cronContext is what cron gives a job on this system. The notes say what
// whynot had to assume.
func cronContext(c Context, s system) (Context, []string) {
	kind := s.cron()
	n := bare(c, "/bin/sh", kind.path)
	if kind.name == "busybox" {
		// This one passes on its own variables, and runs jobs with its own SHELL.
		var notes []string
		env, umask, ok := s.crondEnv()
		if !ok {
			took := "none of yours are there"
			var err error
			if env, umask, err = s.startedWith("1"); err == nil && env["PATH"] != "" {
				took = "they are the ones this system or container started with"
			} else {
				env, umask = map[string]string{"PATH": kind.path}, n.Umask
			}
			notes = append(notes, "BusyBox cron, as on Alpine, gives a job the variables that crond was started with. whynot could not see those, "+
				"so it assumed that "+took+". To be sure, put \"whynot record\" in front of the command in the crontab, and then use \"whynot explain\".")
		}
		for k, v := range map[string]string{"HOME": n.Env["HOME"], "LOGNAME": c.Env["LOGNAME"], "USER": c.Env["USER"]} {
			if env[k] = v; v == "" {
				delete(env, k)
			}
		}
		if env["SHELL"] == "" {
			env["SHELL"] = "/bin/sh"
		}
		n.Env, n.Umask = env, umask
		s.login(&n, "LOGNAME", "USER")
		return n, notes
	}
	env, umask := s.pam(kind.pam)
	for k, v := range env {
		if _, own := n.Env[k]; !own { // cron does not take PATH from there
			n.Env[k] = v
		}
	}
	if umask >= 0 {
		n.Umask = umask
	}
	if kind.user {
		s.login(&n, "LOGNAME", "USER")
	} else {
		s.login(&n, "LOGNAME")
	}
	return n, nil
}

// What systemd 255 on Ubuntu 24.04 gives a service as PATH, and where it looks
// for a program that ExecStart= names without a folder.
const systemdPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin"

// systemdContext is what a system service gets from a unit that sets nothing
// but User=. As root it is a unit without User=. The values were measured with
// systemd 255 on Ubuntu 24.04. Limits that were not checked stay as they are.
func systemdContext(c Context, s system) (Context, []string) {
	n := c.clone()
	var notes []string
	env, ok := s.managerEnv()
	if !ok {
		env = s.localeEnv()
		env["PATH"] = systemdPath
		notes = append(notes, "whynot could not ask systemd for its variables, so it assumed the PATH of Ubuntu 24.04 and the system's locale file.")
	}
	n.Env = env
	n.Cwd, n.TTY, n.Umask, n.NoFile = "/", [3]bool{}, 0o022, 1024
	if s.uid == 0 {
		// Without User=, there is no HOME, SHELL or LOGNAME.
		n.Env["USER"] = "root"
		notes = append(notes, "This imitates a service without User=, which runs as root. It has no HOME, SHELL or LOGNAME.")
	} else {
		name, home, shell := s.name, c.Env["HOME"], c.Env["SHELL"]
		if login, found := s.loginShell(); found {
			shell = login
		}
		if name == "" {
			name = c.Env["USER"]
		}
		// systemd leaves out values that only stand for "none".
		if home == "/nonexistent" {
			home = ""
		}
		if b := filepath.Base(shell); b == "nologin" || b == "false" {
			shell = ""
		}
		for k, v := range map[string]string{"USER": name, "LOGNAME": name, "HOME": home, "SHELL": shell} {
			if v != "" {
				n.Env[k] = v
			}
		}
		notes = append(notes, "This imitates a service with User="+clean(orThis(name, "your-account"), 100)+
			". Without User= it runs as root, with no HOME or SHELL.")
	}
	if c.Script != "" {
		// ExecStart= does not use a shell, so -c stands for /bin/sh -c.
		n.Env["SHELL"] = "/bin/sh"
		notes = append(notes, "ExecStart= has no shell of its own, so whynot ran your code as ExecStart=/bin/sh -c would.")
	}
	return n, notes
}

// managerEnv asks the running systemd which variables it gives every service.
// It runs nothing of the user's.
func (s system) managerEnv() (map[string]string, bool) {
	if s.root != "" { // a test's made-up system
		return nil, false
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil, false
	}
	for _, p := range []string{"/usr/bin/systemctl", "/bin/systemctl"} {
		if !executable(p) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, p, "--system", "show-environment").Output()
		if err != nil {
			return nil, false
		}
		env := parseShowEnvironment(string(out))
		return env, env["PATH"] != ""
	}
	return nil, false
}

// parseShowEnvironment reads NAME=value lines. systemctl writes a value with a
// space or the like as $'...'. One with escapes in it is left out.
func parseShowEnvironment(out string) map[string]string {
	env := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok || !shellName.MatchString(k) || noisyVars[k] {
			continue
		}
		if q, quoted := strings.CutPrefix(v, "$'"); quoted {
			if strings.Contains(q, `\`) {
				continue
			}
			v = strings.TrimSuffix(q, "'")
		}
		env[k] = v
	}
	return env
}

// localeEnv reads the locale that systemd loads when the system starts.
func (s system) localeEnv() map[string]string {
	all := map[string]string{}
	if s.read("/etc/locale.conf") != "" {
		s.envFile("/etc/locale.conf", all)
	} else {
		s.envFile("/etc/default/locale", all)
	}
	env := map[string]string{}
	for k, v := range all {
		if k == "LANG" || k == "LANGUAGE" || (strings.HasPrefix(k, "LC_") && k != "LC_ALL") {
			env[k] = v
		}
	}
	return env
}

// loginShell is the shell of this account in /etc/passwd.
func (s system) loginShell() (string, bool) {
	for _, l := range strings.Split(s.read("/etc/passwd"), "\n") {
		f := strings.Split(l, ":")
		if len(f) == 7 && f[0] == s.name {
			return f[6], true
		}
	}
	return "", false
}

// unitCommand makes the command one that ExecStart= can hold, which needs the
// full path of the program. problem says why systemd could not start it at all.
func unitCommand(s *Snapshot) (notes []string, problem string) {
	c := s.Context
	if c.Script != "" || len(c.Argv) == 0 {
		return nil, ""
	}
	full, err := resolve(c)
	if err != nil {
		return nil, ""
	}
	if !filepath.IsAbs(c.Argv[0]) {
		notes = append(notes, "In the unit, give the full path: ExecStart="+clean(full, 400)+". That is how whynot ran it.")
		s.Context.Argv = append([]string{full}, c.Argv[1:]...)
	}
	if path, plain := noShebang(s.Context); plain {
		problem = "systemd cannot start " + clean(path, 400) + ", because it has no #! line. Add one, such as #!/bin/sh, as its first line."
	}
	return notes, problem
}

// journalNote warns about the one thing a service's output cannot do.
func journalNote(c Context) (string, bool) {
	text := c.Script
	if path, err := resolve(c); text == "" && err == nil {
		if head := (system{}).read(path); strings.HasPrefix(head, "#!") {
			text = head
		}
	}
	if !strings.Contains(text, "/dev/stderr") && !strings.Contains(text, "/dev/stdout") {
		return "", false
	}
	return "In a service, output goes to the journal, so writing to /dev/stdout or /dev/stderr by name fails. A test run cannot imitate that. Write >&2 for errors.", true
}

// ciContext is a clean CI machine. Hosted runners have many tools installed,
// so this is stricter than most of them.
func ciContext(c Context) Context {
	shell := "/bin/bash"
	if !executable(shell) {
		shell = "/bin/sh"
	}
	n := bare(c, shell, "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	n.Env["CI"], n.Env["GITHUB_ACTIONS"], n.Env["LANG"] = "true", "true", "C.UTF-8"
	n.Cwd, n.Zone = projectRoot(c.Cwd), "UTC"
	return n
}

// projectRoot is where a CI job starts: the top folder of the Git checkout.
func projectRoot(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return dir
		}
	}
}

// sshContext is a command run over ssh: the right account and shell, but not an
// interactive one, so most startup files do not count.
func sshContext(c Context, s system) (Context, []string) {
	shell := c.Env["SHELL"]
	if !executable(shell) {
		shell = "/bin/sh"
	}
	n := bare(c, shell, s.sshPath())
	s.login(&n, "LOGNAME", "USER")
	if s.goos == "linux" {
		env, umask := s.pam("sshd")
		for k, v := range env { // PATH counts here, unlike in cron
			n.Env[k] = v
		}
		if umask >= 0 {
			n.Umask = umask
		}
	}
	if s.is("alpine") { // sshd does this itself when it does not use PAM
		n.Env["MAIL"] = "/var/mail/" + n.Env["USER"]
	}
	// Some shells do read a file here, so ask the shell. zsh reads .zshenv, and
	// bash is built to read .bashrc on Debian and Fedora, if these are set.
	su := startupEnv(shell, n)
	for k, v := range map[string]string{"SSH_CLIENT": "127.0.0.1 50000 22", "SSH_CONNECTION": "127.0.0.1 50000 127.0.0.1 22"} {
		if c.Env[k] != "" {
			v = c.Env[k]
		}
		n.Env[k] = v
	}
	ssh := startupEnv(shell, n)
	for k, v := range ssh {
		n.Env[k] = v
	}
	if ssh == nil || su == nil || filepath.Base(shell) != "bash" {
		return n, nil
	}
	var more []string
	for k, v := range ssh {
		if was, ok := su[k]; (!ok || was != v) && !strings.HasPrefix(k, "SSH_") {
			more = append(more, k)
		}
	}
	if len(more) == 0 {
		return n, nil
	}
	sort.Strings(more)
	return n, []string{"bash loads .bashrc here for a command over ssh, up to where it checks for a terminal. For one that su runs it does not, so these are different there: " +
		clean(strings.Join(more, ", "), 300)}
}

// startupEnv returns the variables that a shell ends up with when it runs a
// command in this setup, or nil if it does not work.
func startupEnv(shell string, c Context) map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-c", "/usr/bin/env -0")
	cmd.WaitDelay = time.Second // a startup file can leave something running
	cmd.Dir = c.Cwd
	for k, v := range c.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	// A startup file can print something, which ends up before the first variable.
	env := map[string]string{}
	for _, kv := range strings.Split(string(out), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok && !noisyVars[k] && k != "" && !strings.Contains(k, "\n") {
			env[k] = v
		}
	}
	return env
}

func cmdPlace(place string, args []string) int {
	if runtime.GOOS == "windows" {
		return fail("%s does not work on Windows yet. Use record where the command works and where it fails, and then explain", place)
	}
	fs := newFlags(place)
	var x explainFlags
	x.add(fs)
	script := fs.String("c", "", "")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if (*script == "") == (fs.NArg() == 0) {
		return fail("give one command, like: whynot %s -- ./backup.sh", place)
	}
	here := thisSystem()
	kind := here.cron()
	if place == "cron" && *script != "" {
		typed := *script
		*script, x.cut = crontabLine(typed, kind.name)
		if kind.name == "vixie" && strings.Contains(typed, `\\`) {
			x.about = append(x.about, `cron here turns \\ into \, so whynot tested what is left: `+clean(*script, 1000))
		}
		if x.cut != nil && !x.json {
			newPrinter(os.Stdout).cut(*x.cut)
		}
	}
	if place == "systemd" && runtime.GOOS != "linux" {
		return fail("systemd runs only on Linux. Run this on the machine that has the service")
	}
	good, err := capture(fs.Args(), *script)
	if err != nil {
		return fail("%v", err)
	}
	var about []string
	problem := ""
	if place == "systemd" {
		about, problem = unitCommand(&good)
	}
	bad := good
	switch place {
	case "cron":
		bad.Context, about = cronContext(good.Context, here)
		if kind.name != "busybox" && *script == "" && strings.Contains(good.Context.command(), "%") {
			about = append(about, `cron treats % as a line break. Write \% in your crontab.`)
		}
		bad.Place = "cron"
	case "ci":
		bad.Context, bad.Place = ciContext(good.Context), "clean-ci"
	case "sudo":
		if !x.list && (os.Getuid() == 0 || os.Geteuid() == 0) {
			return fail("cannot test sudo as root. Use a regular account or --list")
		}
		if !x.list && filepath.Base(fs.Arg(0)) == "sudo" {
			return fail("give the command without sudo")
		}
		bad.Context, about = sudoContext(good.Context, here)
		bad.Place = "sudo"
	case "ssh":
		bad.Context, about = sshContext(good.Context, here)
		bad.Place = "ssh"
	case "systemd":
		var more []string
		bad.Context, more = systemdContext(good.Context, here)
		about = append(about, more...)
		if note, ok := journalNote(good.Context); ok {
			about = append(about, note)
		}
		bad.Place = "systemd"
	}
	x.about = append(x.about, about...)
	if problem != "" {
		if x.json {
			x.about = append(x.about, problem)
		} else {
			fmt.Println(problem + "\n")
		}
	}
	code := investigate(good, bad, x)
	if problem != "" && code == 0 && !x.list {
		return 1 // systemd does not start it, even if a test run passes
	}
	if x.cut != nil && code == 0 && !x.list {
		return 1 // cron does not run all of it, even if nothing reports an error
	}
	return code
}

// cmdEnv saves or prints the setup without running a command.
func cmdEnv(args []string) int {
	fs := newFlags("env")
	out := fs.String("o", "", "")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if fs.NArg() > 0 {
		return fail("env takes no command. To run one, use: whynot record")
	}
	s, err := capture(nil, "")
	if err != nil {
		return fail("%v", err)
	}
	s.redact()
	if *out != "" {
		path, err := s.save(*out)
		if err != nil {
			return fail("%v", err)
		}
		fmt.Fprintf(os.Stderr, "whynot: saved this setup in %s\n", path)
		return 0
	}
	newPrinter(os.Stdout).setup(s)
	return 0
}

func cmdDiff(args []string) int {
	fs := newFlags("diff")
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		return flagFail(fs, err)
	}
	if fs.NArg() < 1 || fs.NArg() > 2 {
		return fail("give one saved setup to compare with this shell, or two to compare with each other")
	}
	second, err := load(fs.Arg(fs.NArg() - 1))
	if err != nil {
		return fail("%v", err)
	}
	var first Snapshot
	names := [2]string{"this shell", clean(filepath.Base(fs.Arg(0)), 30)}
	if fs.NArg() == 2 {
		names = [2]string{names[1], clean(filepath.Base(fs.Arg(1)), 30)}
		first, err = load(fs.Arg(0))
	} else {
		first, err = capture(second.Context.Argv, second.Context.Script)
		first.redact()
	}
	if err != nil {
		return fail("%v", err)
	}
	host, _ := os.Hostname()
	_, _, factors, untested, unchecked := compare(first, second, host, nil, true)
	if *asJSON {
		return printJSON(setupDifferences(factors, untested, unchecked))
	}
	newPrinter(os.Stdout).list(names, factors, untested, unchecked)
	return 0
}

// sudoContext models plain sudo without reading sudoers or invoking sudo.
// Leave unknown settings unchanged so they cannot become a guessed cause.
func sudoContext(c Context, s system) (Context, []string) {
	n := c.clone()
	n.Env = map[string]string{"USER": "root", "LOGNAME": "root"}
	for _, k := range []string{"PATH", "HOME", "TERM", "LANG", "LC_ALL", "LC_CTYPE", "DISPLAY"} {
		if v, ok := c.Env[k]; ok {
			n.Env[k] = v
		}
	}
	for _, k := range []string{"SUDO_COMMAND", "SUDO_USER", "SUDO_UID", "SUDO_GID"} {
		n.Env[k] = "<placeholder>"
	}
	const path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	policy := "HOME and PATH are unknown on this system, so both are unchanged."
	switch {
	case s.goos == "darwin":
		policy = "Assuming macOS keeps HOME. PATH is unknown, so it is unchanged."
	case s.is("fedora"):
		n.Env["HOME"], n.Env["PATH"] = "/root", path+":/var/lib/snapd/snap/bin"
		policy = "Assuming Fedora 41 secure_path and HOME=/root."
	case s.is("debian"):
		n.Env["HOME"], n.Env["PATH"] = "/root", path
		policy = "Assuming Debian 12 secure_path and HOME=/root."
	}
	return n, []string{policy, "Assuming env_reset with a small set of kept variables and placeholders for SUDO_*. Local sudo rules can differ.", "Only the environment is simulated. The command runs as your account and cannot test root permissions."}
}
