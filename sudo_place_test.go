package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestSudoPlace(t *testing.T) {
	const path = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	c := Context{Cwd: "/work", TTY: [3]bool{true, true, true}, Umask: 0077,
		Env: map[string]string{"HOME": "/home/me", "PATH": "/tools", "PROJECT": "private", "TERM": "xterm", "SUDO_COMMAND": "private"}}
	for _, tt := range []struct{ os, id, home, path, note string }{
		{"linux", "debian", "/root", path, "Debian"},
		{"linux", "fedora", "/root", path + ":/var/lib/snapd/snap/bin", "Fedora"},
		{"darwin", "", "/home/me", "/tools", "PATH is unknown"},
		{"linux", "other", "/home/me", "/tools", "unknown"},
	} {
		n, notes := sudoContext(c, system{goos: tt.os, ids: []string{tt.id}})
		if n.Cwd != c.Cwd || n.TTY != c.TTY || n.Umask != c.Umask ||
			n.Env["HOME"] != tt.home || n.Env["PATH"] != tt.path || n.Env["PROJECT"] != "" || n.Env["TERM"] != "xterm" ||
			n.Env["USER"] != "root" || n.Env["LOGNAME"] != "root" ||
			!strings.Contains(strings.Join(notes, " "), tt.note) {
			t.Errorf("%s: %+v %v", tt.id, n, notes)
		}
		for _, k := range []string{"SUDO_COMMAND", "SUDO_USER", "SUDO_UID", "SUDO_GID"} {
			if n.Env[k] != "<placeholder>" {
				t.Errorf("%s: %s", tt.id, k)
			}
		}
	}
	if c.Env["PROJECT"] != "private" || c.Env["HOME"] != "/home/me" {
		t.Fatal("changed original environment")
	}
}

func TestSudoCLI(t *testing.T) {
	b := newBox(t)
	out, code := b.whynot(side{}, "sudo", "--list", "--json", "--", "touch", "marker")
	if code != 0 || !strings.Contains(out, "setup_notes") || !strings.Contains(out, "root permissions") {
		t.Fatal(out)
	}
	if _, err := os.Stat(b.dir + "/marker"); !os.IsNotExist(err) {
		t.Fatal("list ran command")
	}
	out, code = b.whynot(side{}, "sudo", "--yes", "--", "/usr/bin/true")
	if os.Geteuid() == 0 {
		if code == 0 || !strings.Contains(out, "as root") {
			t.Fatal(out)
		}
		return
	}
	if code != 0 || !strings.Contains(out, "simulated") || strings.Contains(out, "there too") {
		t.Fatal(out)
	}
	out, code = b.whynot(side{}, "sudo", "--yes", "--", "/nonexistent/sudo", "true")
	if code == 0 || !strings.Contains(out, "without sudo") {
		t.Fatal(out)
	}
	// Check the real effective user, even when USER is set to root.
	out, code = b.whynot(side{}, "sudo", "--yes", "-c", `test "$(/usr/bin/id -u)" = `+strconv.Itoa(os.Geteuid()))
	if code != 0 || !strings.Contains(out, "simulated") {
		t.Fatal(out)
	}
	out, code = b.whynot(side{env: []string{"PROJECT=demo"}}, "sudo", "--yes", "--", "/bin/sh", "-c", `test "$PROJECT" = demo`)
	if code == 0 || !strings.Contains(out, "PROJECT") || !strings.Contains(out, "sudo --preserve-env=PROJECT") {
		t.Fatal(out)
	}
}
