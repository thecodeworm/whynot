package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSystemName(t *testing.T) {
	needsUnix(t, "paths from /")
	for _, c := range []struct{ path, text, want string }{
		{"etc/os-release", "NAME=\"Fake Linux\"\nPRETTY_NAME=\"Fake Linux 3.23\"\n", "Fake Linux 3.23"},
		{"usr/lib/os-release", "PRETTY_NAME='Fake Linux 12'\n", "Fake Linux 12"},
		{"etc/os-release", "PRETTY_NAME=Fake\r\n", "Fake"},
		{"etc/os-release", "NAME=Fake\n", ""},
		{"etc/nothing", "", ""},
	} {
		b := newBox(t)
		b.write(c.path, c.text)
		if got := systemName("linux", b.dir); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.path, c.text, got, c.want)
		}
	}
	if runtime.GOOS == "darwin" {
		if got := systemName("darwin", ""); !strings.HasPrefix(got, "macOS ") {
			t.Errorf("on a Mac: got %q", got)
		}
	}
}

func TestSystemVersion(t *testing.T) {
	needsUnix(t, "a Unix shell to run")
	t.Parallel()
	b := newBox(t)
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	save := func(name, host, system, mode string, code int) {
		s := Snapshot{Version: 1, Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH, System: system, ExitCode: code,
			Context: Context{Argv: []string{"/bin/sh", "-c", `test "$MODE" = good`}, Cwd: b.dir, Env: map[string]string{"MODE": mode}, Umask: 0o022}}
		if _, err := s.save(filepath.Join(b.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	kind := runtime.GOOS + "/" + runtime.GOARCH
	line := func(good, bad string) string {
		return "  - machine: " + host + " (" + good + ") vs " + host + " (" + bad + ")\n"
	}
	for _, c := range []struct{ name, good, bad, want string }{
		{"two versions", "Fake Linux 1", "Fake Linux 2", line(kind+", Fake Linux 1", kind+", Fake Linux 2")},
		{"the same version", "Fake Linux 1", "Fake Linux 1", ""},
		{"an old pass", "", "Fake Linux 2", ""},
		{"an old failure", "Fake Linux 1", "", ""},
		{"two old ones", "", "", ""},
		{"strange text", "Fake\x1b[31m\nLinux", "Fake Linux 2", line(kind+", Fake?[31m Linux", kind+", Fake Linux 2")},
	} {
		save("good.json", host, c.good, "good", 0)
		save("bad.json", host, c.bad, "good", 1) // no difference that can be switched
		for _, args := range [][]string{{"diff"}, {"explain", "--list"}, {"explain", "--yes"}} {
			out, _ := b.whynot(side{}, append(args, "good.json", "bad.json")...)
			if c.want == "" && strings.Contains(out, "machine:") || !strings.Contains(out, c.want) || strings.Contains(out, "\x1b") {
				t.Errorf("%s, %v: want %q in\n%s", c.name, args, c.want, out)
			}
		}
	}

	// On another machine, a proven cause is still the only thing named.
	save("good.json", host, "Fake Linux 1", "good", 0)
	save("bad.json", "elsewhere", "Fake Linux 2", "bad", 1)
	out, code := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
	if code != 0 || !strings.Contains(out, "MODE is bad where it fails") || strings.Contains(out, "Fake Linux") {
		t.Errorf("explain with a cause: exit %d\n%s", code, out)
	}
	// With nothing to switch, explain lists both names.
	save("bad.json", "elsewhere", "Fake Linux 2", "good", 1)
	out, _ = b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
	if _, listed, _ := strings.Cut(out, "cannot test here"); !strings.Contains(listed, kind+", Fake Linux 1") || !strings.Contains(listed, kind+", Fake Linux 2") {
		t.Errorf("explain across machines:\n%s", out)
	}

	// This machine's own name is recorded and shown, and summary compares it.
	here := systemName(runtime.GOOS, "")
	want := "machine        " + kind
	if here != "" {
		want += ", " + here
	}
	if out, code := b.whynot(side{}, "env"); code != 0 || !strings.Contains(out, want+"\n") {
		t.Errorf("env: exit %d, want %q in\n%s", code, want, out)
	}
	if out, code := b.whynot(side{}, "env", "-o", "here.json"); code != 0 {
		t.Fatal(out)
	}
	if s, err := loadFile(filepath.Join(b.dir, "here.json")); err != nil || s.System != here {
		t.Errorf("saved %q, want %q (%v)", s.System, here, err)
	}
	b.write("log.txt", "it failed\n")
	for _, system := range []string{"Fake Linux 1", here, ""} {
		save("there.json", host, system, "good", 0)
		out, code := b.whynot(side{}, "summary", "--setup", "there.json", "log.txt")
		differs := here != "" && system != "" && system != here
		if code != 0 || strings.Contains(out, "\nmachine ") != differs || differs && !strings.Contains(out, kind+", Fake Linux 1") {
			t.Errorf("summary with %q: exit %d\n%s", system, code, out)
		}
	}
}
