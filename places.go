package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// cronContext is what cron gives a job on macOS, Debian and Ubuntu by default.
func cronContext(c Context) Context {
	return bare(c, "/bin/sh", "/usr/bin:/bin")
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

// sshContext is a command run by ssh, su or sudo -i -u: the right account and
// shell, but not an interactive one, so .bashrc and .zshrc do not count.
func sshContext(c Context) Context {
	shell := c.Env["SHELL"]
	if !executable(shell) {
		shell = "/bin/sh"
	}
	path := "/usr/local/bin:/usr/bin:/bin:/usr/games"
	if runtime.GOOS == "darwin" {
		path = "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	n := bare(c, shell, path)
	// Some shells do read a file here (zsh reads .zshenv), so ask the shell.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-c", "/usr/bin/env -0")
	cmd.WaitDelay = time.Second // a startup file can leave something running
	cmd.Dir = n.Cwd
	for k, v := range n.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.Output()
	if err != nil {
		return n
	}
	for _, kv := range strings.Split(string(out), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok && !noisyVars[k] && k != "" && !strings.Contains(k, "\n") {
			n.Env[k] = v
		}
	}
	return n
}

func cmdPlace(place string, args []string) int {
	fs := newFlags(place)
	var x explainFlags
	x.add(fs)
	script := fs.String("c", "", "")
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
	}
	if (*script == "") == (fs.NArg() == 0) {
		return fail("give one command, like: whynot %s -- ./backup.sh", place)
	}
	if place == "cron" && *script != "" {
		*script, x.cut = crontabLine(*script)
		if x.cut != nil && !x.json {
			newPrinter(os.Stdout).cut(*x.cut)
		}
	}
	good, err := capture(fs.Args(), *script)
	if err != nil {
		return fail("%v", err)
	}
	bad := good
	switch place {
	case "cron":
		bad.Context, bad.Place = cronContext(good.Context), "cron"
	case "ci":
		bad.Context, bad.Place = ciContext(good.Context), "clean-ci"
	case "ssh":
		bad.Context, bad.Place = sshContext(good.Context), "ssh"
	}
	code := investigate(good, bad, x)
	if x.cut != nil && code == 0 && !x.list {
		return 1 // cron does not run all of it, even if nothing reports an error
	}
	if place == "cron" && !x.json && *script == "" && strings.Contains(good.Context.command(), "%") {
		fmt.Println(`Also: cron treats % as a line break. Write \% in your crontab.`)
	}
	return code
}

// cmdEnv saves or prints the setup without running a command.
func cmdEnv(args []string) int {
	fs := newFlags("env")
	out := fs.String("o", "", "")
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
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
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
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
	newPrinter(os.Stdout).list(names, factors, untested, unchecked)
	return 0
}
