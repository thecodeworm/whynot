package main

import (
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// fakeSystem makes a small copy of a system's files. A name that starts with
// "-> " is a link.
func fakeSystem(t *testing.T, files map[string]string) system {
	b := newBox(t)
	for n, body := range files {
		if to, ok := strings.CutPrefix(body, "-> "); ok {
			b.write(n+".d/x", "")
			if err := os.Symlink(to, b.dir+"/"+n); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b.write(n, body)
	}
	s := systemAt("linux", b.dir)
	s.uid, s.name, s.group = 1000, "sam", "sam"
	return s
}

const (
	debianRelease = "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nVERSION_ID=\"13\"\nID=debian\n"
	ubuntuRelease = "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\n"
	alpineRelease = "NAME=\"Alpine Linux\"\nID=alpine\nVERSION_ID=3.25.1\n"
	fedoraRelease = "ID=fedora\nVERSION_ID=45\n"
	rhelRelease   = "ID=\"almalinux\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.9\"\n"
)

func TestKindsOfCron(t *testing.T) {
	needsUnix(t, "links that anyone may make")
	const long, short = "/usr/bin:/bin:/usr/sbin:/sbin", "/usr/bin:/bin"
	for name, c := range map[string]struct {
		files map[string]string
		want  cronKind
	}{
		"Debian":            {map[string]string{"etc/os-release": debianRelease, "usr/sbin/cron": "\x7fELF /usr/bin:/bin"}, cronKind{"vixie", short, false, "cron"}},
		"Ubuntu, no cron":   {map[string]string{"etc/os-release": ubuntuRelease}, cronKind{"vixie", short, false, "cron"}},
		"Fedora":            {map[string]string{"etc/os-release": fedoraRelease, "usr/sbin/crond": "\x7fELF cronie 1.7.2 " + long}, cronKind{"cronie", long, true, "crond"}},
		"RHEL 9":            {map[string]string{"etc/os-release": rhelRelease, "usr/sbin/crond": "\x7fELF cronie 1.5.7 " + short}, cronKind{"cronie", short, true, "crond"}},
		"RHEL 9, no cron":   {map[string]string{"etc/os-release": rhelRelease}, cronKind{"cronie", short, true, "crond"}},
		"openSUSE":          {map[string]string{"usr/sbin/cron": "\x7fELF cronie 1.7.2 " + long}, cronKind{"cronie", long, true, "crond"}},
		"Alpine":            {map[string]string{"etc/os-release": alpineRelease, "usr/sbin/crond": "-> /bin/busybox"}, cronKind{"busybox", "/sbin:/usr/sbin:/bin:/usr/bin", true, ""}},
		"Alpine and cronie": {map[string]string{"etc/os-release": alpineRelease, "usr/sbin/crond": "\x7fELF cronie " + long}, cronKind{"cronie", long, true, "crond"}},
	} {
		if got := fakeSystem(t, c.files).cron(); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
	if got := systemAt("darwin", t.TempDir()).cron(); got != (cronKind{"vixie", short, true, ""}) {
		t.Errorf("macOS: %+v", got)
	}
}

// The files are from Debian 13, and so are the values: this is what a job had.
func TestDebianCron(t *testing.T) {
	files := map[string]string{
		"etc/os-release":     debianRelease,
		"etc/login.defs":     "#UMASK\t077\nUSERGROUPS_ENAB yes\n",
		"etc/environment":    "FROMENV=1\nQUOTED=\"a b\"\nexport EXPORTED=x\n# comment=1\nHASHVAL=a#b\nSPACED = z\nPATH=\"/envpath:/usr/bin:/bin\"\nLANG=fromenv\n",
		"etc/default/locale": "LANG=C.UTF-8\n",
		"etc/pam.d/cron": "# The PAM configuration file for the cron daemon\n@include common-auth\nsession    required     pam_loginuid.so\n" +
			"session       required   pam_env.so\nsession       required   pam_env.so envfile=/etc/default/locale\n@include common-session-noninteractive \n",
		"etc/pam.d/common-session-noninteractive": "session\t[default=1]\t\t\tpam_permit.so\nsession optional\t\t\tpam_umask.so\n",
	}
	here := Context{Cwd: "/", Umask: 0o077, Env: map[string]string{"HOME": "/home/sam", "USER": "sam", "LOGNAME": "sam", "LANG": "C.UTF-8"}}
	want := map[string]string{"HOME": "/home/sam", "LOGNAME": "sam", "SHELL": "/bin/sh", "PATH": "/usr/bin:/bin",
		"FROMENV": "1", "QUOTED": "a b", "EXPORTED": "x", "HASHVAL": "a", "LANG": "C.UTF-8"}
	got, notes := cronContext(here, fakeSystem(t, files))
	if !reflect.DeepEqual(got.Env, want) || got.Umask != 0o002 || len(notes) != 0 {
		t.Errorf("umask %03o, %q\n%q", got.Umask, notes, got.Env)
	}
	// Nothing installed: the same, because that is what Debian's cron comes with.
	delete(files, "etc/pam.d/cron")
	if got, _ := cronContext(here, fakeSystem(t, files)); !reflect.DeepEqual(got.Env, want) || got.Umask != 0o002 {
		t.Errorf("without cron: umask %03o\n%q", got.Umask, got.Env)
	}
	root := fakeSystem(t, files)
	root.uid, root.name, root.group = 0, "root", "root"
	if got, _ := cronContext(here, root); got.Umask != 0o022 || got.Env["LOGNAME"] != "root" {
		t.Errorf("root: umask %03o\n%q", got.Umask, got.Env)
	}
}

func TestBusyBoxCron(t *testing.T) {
	needsUnix(t, "links that anyone may make")
	files := map[string]string{"etc/os-release": alpineRelease, "usr/sbin/crond": "-> /bin/busybox", "proc/1/comm": "sh\n"}
	here := Context{Cwd: "/", Env: map[string]string{"HOME": "/root", "MY_VAR": "yes"}}
	got, notes := cronContext(here, fakeSystem(t, files))
	if len(notes) != 1 || !strings.Contains(notes[0], "assumed") || got.Env["MY_VAR"] != "" || got.Umask != 0o022 {
		t.Errorf("not running: %q %+v", notes, got)
	}
	files["proc/1/environ"] = "MY_VAR=yes\x00PATH=/extra:/bin\x00"
	got, notes = cronContext(here, fakeSystem(t, files))
	if len(notes) != 1 || !strings.Contains(notes[0], "container started with") || got.Env["MY_VAR"] != "yes" {
		t.Errorf("only the first program: %q %+v", notes, got)
	}
	files["proc/53/comm"], files["proc/53/status"] = "crond\n", "Name:\tcrond\nUmask:\t0027\n"
	files["proc/53/environ"] = "MY_VAR=yes\x00USER=boss\x00LOGNAME=boss\x00SHELL=/bin/bash\x00PATH=/extra:/bin\x00PWD=/x\x00"
	got, notes = cronContext(here, fakeSystem(t, files))
	want := map[string]string{"HOME": "/root", "LOGNAME": "sam", "USER": "sam", "SHELL": "/bin/bash", "PATH": "/extra:/bin", "MY_VAR": "yes"}
	if !reflect.DeepEqual(got.Env, want) || got.Umask != 0o027 || len(notes) != 0 {
		t.Errorf("umask %03o, %q\n%q", got.Umask, notes, got.Env)
	}
	// Two that differ: nobody knows which one runs the job.
	files["proc/52/comm"], files["proc/52/environ"] = "crond\n", "" // has ended
	if _, notes = cronContext(here, fakeSystem(t, files)); len(notes) != 0 {
		t.Errorf("one has ended: %q", notes)
	}
	files["proc/54/comm"], files["proc/54/environ"] = "crond\n", "PATH=/bin\x00"
	if _, notes = cronContext(here, fakeSystem(t, files)); len(notes) != 1 {
		t.Errorf("two: %q", notes)
	}
	f := Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}
	if got := fix(f, "busybox-cron", Context{}, ""); !strings.Contains(got, "takes no variables") || !strings.Contains(got, "export REGION=eu") {
		t.Error(got)
	}
}

// What sshd gave on each system.
func TestSSHPath(t *testing.T) {
	const all = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	for _, c := range []struct{ release, root, user string }{
		{debianRelease, all, "/usr/local/bin:/usr/bin:/bin:/usr/games"},
		{ubuntuRelease, all, all + ":/usr/games"},
		{alpineRelease, all, all},
		{fedoraRelease, "/usr/local/bin:/usr/bin", "/usr/local/bin:/usr/bin"},
		{rhelRelease, "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin", "/usr/local/bin:/usr/bin:/usr/local/sbin:/usr/sbin"},
	} {
		s := fakeSystem(t, map[string]string{"etc/os-release": c.release})
		if got := s.sshPath(); got != c.user {
			t.Errorf("%s: %s", c.release, got)
		}
		s.uid = 0
		if got := s.sshPath(); got != c.root {
			t.Errorf("%s as root: %s", c.release, got)
		}
	}
	// /etc/environment sets the PATH of a login, unlike that of a cron job.
	s := fakeSystem(t, map[string]string{"etc/os-release": ubuntuRelease, "etc/environment": "PATH=\"/usr/bin:/snap/bin\"\nFROMENV=1\n"})
	got, _ := sshContext(Context{Env: map[string]string{"HOME": "/", "SHELL": "/bin/sh"}}, s)
	if got.Env["PATH"] != "/usr/bin:/snap/bin" || got.Env["FROMENV"] != "1" || got.Env["USER"] != "sam" {
		t.Errorf("%q", got.Env)
	}
}

func TestUmaskOfALogin(t *testing.T) {
	files := map[string]string{
		"etc/os-release":      fedoraRelease,
		"etc/login.defs":      "UMASK\t\t022\nUSERGROUPS_ENAB yes\n",
		"etc/pam.d/sshd":      "session    include      postlogin\n-session optional [x=y] broken\n",
		"etc/pam.d/postlogin": "session optional                   pam_umask.so silent\n",
	}
	if _, got := fakeSystem(t, files).pam("sshd"); got != 0o022 { // as on Fedora 45
		t.Errorf("got %03o", got)
	}
	files["etc/pam.d/postlogin"] = "session optional pam_umask.so usergroups umask=027\n"
	if _, got := fakeSystem(t, files).pam("sshd"); got != 0o007 {
		t.Errorf("with options: got %03o", got)
	}
	if _, got := fakeSystem(t, files).pam("crond"); got != -1 {
		t.Errorf("without PAM: got %03o", got)
	}
}

// Debian and Fedora build bash to read .bashrc for a command over ssh.
func TestSSHLoadsBashrc(t *testing.T) {
	needsUnix(t, "bash")
	t.Parallel()
	b := newBox(t)
	b.write(".bashrc", "export FROMRC=1\n")
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	cmd := exec.Command(bash, "-c", "echo $FROMRC")
	cmd.Env = []string{"HOME=" + b.dir, "SSH_CLIENT=1 2 3"}
	loads, _ := cmd.Output()
	s := side{env: []string{"SHELL=" + bash, "FROMRC=1"}}
	out, code := b.whynot(s, "ssh", "--yes", "-c", `test -n "$FROMRC"`)
	if string(loads) != "1\n" {
		if code != 1 || !strings.Contains(out, "FROMRC is not set where it fails") {
			t.Errorf("exit %d\n%s", code, out)
		}
		t.Skip("this bash does not load .bashrc over ssh")
	}
	if code != 0 || !strings.Contains(out, "It works there too") || !strings.Contains(out, "one that su runs it does not, so these are different there: FROMRC") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestRecordWithoutPath(t *testing.T) {
	needsUnix(t, "ls")
	t.Parallel()
	b := newBox(t)
	run := func(env []string, args ...string) (string, int) {
		cmd := exec.Command(self, args...)
		cmd.Dir, cmd.Env = b.dir, append([]string{"WHYNOT_TEST_MAIN=1", "WHYNOT_DIR=" + b.dir + "/store", "HOME=" + b.dir}, env...)
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	if out, code := run(nil, "record", "-o", "good.json", "--", "ls", "-d", "/"); code != 0 || !strings.HasPrefix(out, "/\n") {
		t.Errorf("no PATH: exit %d\n%s", code, out)
	}
	// An empty PATH is the current folder.
	if out, code := run([]string{"PATH="}, "record", "-o", "bad.json", "--", "ls", "-d", "/"); code != 127 {
		t.Errorf("empty PATH: exit %d\n%s", code, out)
	}
	if out, code := run([]string{"PATH=/usr/bin:/bin"}, "explain", "--yes", "good.json", "bad.json"); code != 0 || !strings.Contains(out, "PATH is set where it fails (empty)") {
		t.Errorf("explain: exit %d\n%s", code, out)
	}
	if got := (system{goos: "darwin"}).defaultPath(); got != "/usr/bin:/bin" {
		t.Error(got)
	}
	if got := fakeSystem(t, map[string]string{"lib/ld-musl-aarch64.so.1": ""}).defaultPath(); got != "/usr/local/bin:/bin:/usr/bin" {
		t.Error("musl:", got)
	}
}

func TestLimitThatCannotBeRecreated(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("files.sh", "#!/bin/sh\n[ \"$(ulimit -n)\" -ge 300 ]\n")
	b.whynot(side{setup: "ulimit -Sn 400"}, "record", "-o", "good.json", "--", "./files.sh")
	b.whynot(side{setup: "ulimit -Sn 200"}, "record", "-o", "bad.json", "--", "./files.sh")
	b.whynot(side{setup: "ulimit -Sn 400"}, "record", "-o", "also.json", "--", "sh", "-c", "exit 1")
	if out, code := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json"); code != 0 || !strings.Contains(out, "open-file limit is 200 where it fails, but 400") {
		t.Errorf("exit %d\n%s", code, out)
	}
	low := side{setup: "ulimit -n 250"}
	if out, code := b.whynot(low, "explain", "--yes", "good.json", "bad.json"); code != 3 || !strings.Contains(out, "open-file limit: 400 vs 200 (this shell may set at most 250)") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, _ := b.whynot(low, "explain", "--yes", "good.json", "also.json"); !strings.Contains(out, "open-file limit: both had 400") {
		t.Error(out)
	}
}
