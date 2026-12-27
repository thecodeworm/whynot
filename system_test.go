package main

import (
	"os"
	"os/exec"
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
// What sshd gave on each system.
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
func TestRecordWithoutPath(t *testing.T) {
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
