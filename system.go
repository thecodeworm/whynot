package main

// How cron and sshd start a command is not the same on every system. The
// values here are what they did on Debian 12 and 13, Ubuntu 24.04 and 26.04,
// Fedora 45, AlmaLinux 9, openSUSE Tumbleweed, Arch and Alpine 3. Those for
// FreeBSD come from its source code, and were not tested.

import (
	"io"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// system is the machine a place is imitated on. Tests make up their own.
type system struct {
	goos    string
	root    string   // "" except in tests, where it holds a small copy of /
	ids     []string // the names in os-release, the most exact one first
	version int
	uid     int
	name    string // of the account, or "" if it is not known
	group   string // its main group
}

func thisSystem() system { return systemAt(runtime.GOOS, "") }

func systemAt(goos, root string) system {
	s := system{goos: goos, root: root, uid: os.Getuid()}
	for _, l := range strings.Split(s.read("/etc/os-release"), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			s.ids = append([]string{v}, s.ids...)
		case "ID_LIKE":
			s.ids = append(s.ids, strings.Fields(v)...)
		case "VERSION_ID":
			major, _, _ := strings.Cut(v, ".")
			s.version, _ = strconv.Atoi(major)
		}
	}
	if u, err := user.Current(); err == nil {
		s.name = u.Username
		if g, err := user.LookupGroupId(u.Gid); err == nil {
			s.group = g.Name
		}
	}
	return s
}

// systemName is a short name for the system and its version, or "" if it cannot
// be found. root is "" except in tests.
func systemName(goos, root string) string {
	switch goos {
	case "linux":
		s := system{root: root}
		text := s.read("/etc/os-release")
		if text == "" {
			text = s.read("/usr/lib/os-release") // where it is when /etc has none
		}
		for _, l := range strings.Split(text, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), "PRETTY_NAME="); ok {
				return strings.Trim(v, `"'`)
			}
		}
	case "darwin":
		cmd := exec.Command("/usr/bin/sw_vers", "-productVersion")
		cmd.Dir, cmd.Env = "/", []string{}
		out, err := cmd.Output()
		if v := strings.TrimSpace(string(out)); err == nil && v != "" {
			return "macOS " + v
		}
	}
	return ""
}

// machine is the kind of machine a recording is from, safe to print.
func (s Snapshot) machine() string {
	m := s.OS + "/" + s.Arch
	if s.System != "" {
		m += ", " + clean(s.System, 60)
	}
	return m
}

// otherSystem says if two recordings name different systems. An old recording
// names none, which says nothing about whether they differ.
func otherSystem(a, b Snapshot) bool {
	return a.System != "" && b.System != "" && a.System != b.System
}

func (s system) is(id string) bool { return has(s.ids, id) }

// read returns the text of a file, or "" if there is none.
func (s system) read(path string) string {
	f, err := openRegular(s.root + path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 8<<20)) // enough for a program too
	return string(b)
}

// login adds the names a service gives the account.
func (s system) login(c *Context, names ...string) {
	for _, k := range []string{"LOGNAME", "USER"} {
		if !has(names, k) {
			delete(c.Env, k)
		} else if s.name != "" {
			c.Env[k] = s.name
		}
	}
}

// cronKind is one of the programs that systems use as cron.
type cronKind struct {
	name string // vixie, cronie or busybox
	path string // the PATH it gives a job
	user bool   // it sets USER, not only LOGNAME
	pam  string // its file in /etc/pam.d
}

const shortPath, pathWithSbin = "/usr/bin:/bin", "/usr/bin:/bin:/usr/sbin:/sbin"

func (s system) cron() cronKind {
	switch s.goos {
	case "linux":
	case "freebsd":
		return cronKind{name: "vixie", path: "/sbin:/bin:/usr/sbin:/usr/bin:/usr/local/sbin:/usr/local/bin", user: true}
	default:
		return cronKind{name: "vixie", path: shortPath, user: true}
	}
	// PATH is a part of BusyBox's own variables. This one is only for when
	// those cannot be seen: what the first program of a system has.
	busybox := cronKind{name: "busybox", path: "/sbin:/usr/sbin:/bin:/usr/bin", user: true}
	cronie := cronKind{name: "cronie", path: shortPath, user: true, pam: "crond"}
	debian := cronKind{name: "vixie", path: shortPath, user: !s.is("debian"), pam: "cron"}
	for _, p := range []string{"/usr/sbin/crond", "/sbin/crond", "/usr/bin/crond", "/usr/sbin/cron"} {
		if to, err := os.Readlink(s.root + p); err == nil && strings.HasPrefix(filepath.Base(to), "busybox") {
			return busybox
		}
		body := s.read(p)
		switch {
		case body == "":
			continue
		case !strings.Contains(body, "cronie"):
			return debian
		case strings.Contains(body, pathWithSbin): // newer versions
			cronie.path = pathWithSbin
		}
		return cronie
	}
	// No cron is installed here, so go by what the system normally has.
	switch {
	case s.is("alpine"):
		return busybox
	case s.is("rhel") && s.version < 10:
		return cronie
	case s.is("fedora"), s.is("suse"), s.is("opensuse"), s.is("arch"):
		cronie.path = pathWithSbin
		return cronie
	}
	return debian
}

// crondEnv reads the variables and the umask that the running crond was started
// with. ok is false when there is none, when this account may not see them, or
// when there are several that differ.
func (s system) crondEnv() (env map[string]string, umask int, ok bool) {
	entries, _ := os.ReadDir(s.root + "/proc")
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		if name, _ := os.ReadFile(s.root + "/proc/" + e.Name() + "/comm"); strings.TrimSpace(string(name)) != "crond" {
			continue
		}
		this, mask, err := s.startedWith(e.Name())
		if err == nil && len(this) == 0 { // one that has ended
			continue
		}
		if err != nil || (ok && !maps.Equal(this, env)) {
			return nil, 0, false
		}
		env, umask, ok = this, mask, true
	}
	return env, umask, ok
}

// startedWith reads the variables a program was started with, and its umask.
// Only root and the program's own account may see them, and in a container not
// even root can when the program has changed accounts.
func (s system) startedWith(pid string) (env map[string]string, umask int, err error) {
	body, err := os.ReadFile(s.root + "/proc/" + pid + "/environ")
	if err != nil {
		return nil, 0, err
	}
	env, umask = map[string]string{}, 0o022
	for _, kv := range strings.Split(string(body), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok && plainName(k) && !noisyVars[k] && !strings.HasPrefix(k, "WHYNOT_") {
			env[k] = v
		}
	}
	status, _ := os.ReadFile(s.root + "/proc/" + pid + "/status")
	if _, v, ok := strings.Cut(string(status), "Umask:"); ok {
		v, _, _ = strings.Cut(v, "\n")
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 8, 32); err == nil {
			umask = int(n)
		}
	}
	return env, umask, nil
}

// pam reads what PAM does when a service starts something: the variables it
// loads from files, and the umask it sets. umask is -1 when it sets none.
func (s system) pam(service string) (env map[string]string, umask int) {
	env, umask = map[string]string{}, -1
	seen := map[string]bool{}
	var follow func(name string) bool
	follow = func(name string) bool {
		if seen[name] {
			return true
		}
		seen[name] = true
		text := s.read("/etc/pam.d/" + name)
		if text == "" {
			text = s.read("/usr/lib/pam.d/" + name)
		}
		for _, l := range strings.Split(text, "\n") {
			l, _, _ = strings.Cut(l, "#")
			f := strings.Fields(l)
			if len(f) == 2 && f[0] == "@include" {
				follow(f[1])
			}
			if len(f) < 3 {
				continue
			}
			kind := strings.TrimPrefix(f[0], "-")
			if kind != "session" && kind != "auth" {
				continue
			}
			if f[1] == "include" || f[1] == "substack" {
				follow(f[2])
				continue
			}
			module := 2 // the part before it can be several words: [a=b c=d]
			for module < len(f)-1 && !strings.HasSuffix(f[module], ".so") {
				module++
			}
			switch filepath.Base(f[module]) {
			case "pam_umask.so":
				umask = s.umask(f[module+1:])
			case "pam_env.so":
				from := "/etc/environment"
				for _, option := range f[module+1:] {
					if to, ok := strings.CutPrefix(option, "envfile="); ok {
						from = to
					}
				}
				if !has(f, "readenv=0") {
					s.envFile(from, env)
				}
			}
		}
		return text != ""
	}
	if !follow(service) && s.is("debian") { // not installed, so what it would have
		s.envFile("/etc/environment", env)
		s.envFile("/etc/default/locale", env)
		follow("common-session-noninteractive")
	}
	return env, umask
}

// envFile adds the variables in a file such as /etc/environment, read the way
// pam_env does: not a shell script, only NAME=value lines.
func (s system) envFile(path string, env map[string]string) {
	for _, l := range strings.Split(s.read(path), "\n") {
		l, _, _ = strings.Cut(l, "#")
		k, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
		if !ok || !shellName.MatchString(k) {
			continue
		}
		for _, q := range []string{`"`, "'"} {
			if strings.HasPrefix(v, q) {
				v = strings.TrimSuffix(v[1:], q)
				break
			}
		}
		env[k] = v
	}
}

// umask is what pam_umask sets for this account.
func (s system) umask(options []string) int {
	mask, groups := 0o022, has(options, "usergroups")
	for _, l := range strings.Split(s.read("/etc/login.defs"), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "UMASK":
			if n, err := strconv.ParseInt(f[1], 8, 32); err == nil {
				mask = int(n)
			}
		case "USERGROUPS_ENAB":
			// Only Debian's version looks at this.
			if s.is("debian") && !has(options, "nousergroups") {
				groups = groups || f[1] == "yes"
			}
		}
	}
	for _, o := range options {
		if v, ok := strings.CutPrefix(o, "umask="); ok {
			if n, err := strconv.ParseInt(v, 8, 32); err == nil {
				mask = int(n)
			}
		}
	}
	// An account with a group of its own shares its files with that group.
	if groups && s.uid != 0 && s.name != "" && s.name == s.group {
		mask = mask&^0o070 | mask>>3&0o070
	}
	return mask
}

// sshPath is the PATH that sshd gives a command, before PAM or a startup file
// changes it.
func (s system) sshPath() string {
	const all = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	root := s.uid == 0
	switch {
	case s.goos == "darwin":
		return pathWithSbin
	case s.goos == "freebsd":
		return "/sbin:/bin:/usr/sbin:/usr/bin:/usr/local/sbin:/usr/local/bin"
	case s.is("alpine"):
		return all
	case s.is("suse"), s.is("opensuse"):
		return pathWithSbin
	case s.is("rhel") && root:
		return "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin"
	case s.is("rhel"):
		return "/usr/local/bin:/usr/bin:/usr/local/sbin:/usr/sbin"
	case s.is("fedora"):
		return "/usr/local/bin:/usr/bin"
	case root:
		return all
	case s.is("ubuntu"):
		return all + ":/usr/games"
	}
	return "/usr/local/bin:/usr/bin:/bin:/usr/games"
}

// defaultPath is where the system looks for a program when PATH is not set at
// all. An empty PATH is something else: it means the current folder. From
// sysdeps/unix/confstr.h in glibc, src/process/execvp.c in musl, and paths.h in
// macOS and FreeBSD.
func (s system) defaultPath() string {
	switch s.goos {
	case "linux":
		if musl, _ := filepath.Glob(s.root + "/lib/ld-musl-*"); len(musl) > 0 {
			return "/usr/local/bin:/bin:/usr/bin"
		}
		return "/bin:/usr/bin"
	case "freebsd":
		return "/sbin:/bin:/usr/sbin:/usr/bin:/usr/local/sbin:/usr/local/bin"
	case "windows":
		return ""
	}
	return shortPath
}

// searchPath is where a command with these variables looks for programs.
func searchPath(env map[string]string) string {
	if path, ok := env["PATH"]; ok {
		return path
	}
	return system{goos: runtime.GOOS}.defaultPath()
}
