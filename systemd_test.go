package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// What systemd 255 gave real services with and without User=.
func TestSystemdContext(t *testing.T) {
	needsUnix(t, "systemd")
	root := fakeRoot(t, map[string]string{
		"etc/passwd":         "sam:x:1000:1000::/home/sam:/bin/zsh\nnobody:x:65534:65534::/nonexistent:/usr/sbin/nologin\n",
		"etc/default/locale": "LANG=de_DE.UTF-8\nLC_TIME=en_GB.UTF-8\nLC_ALL=C\n",
		"etc/environment":    "NOT_FOR_SERVICES=1\n",
	})
	shell := Context{Cwd: "/home/sam/proj", Argv: []string{"x"}, TTY: [3]bool{true, true, true}, Umask: 0o002,
		Env: map[string]string{"HOME": "/home/sam", "SHELL": "/bin/bash", "PATH": "/opt/x", "TERM": "xterm"}}
	for _, tc := range []struct {
		name string
		s    system
		home string
		want map[string]string
	}{
		{"User=sam", system{goos: "linux", root: root, uid: 1000, name: "sam"}, "/home/sam",
			map[string]string{"USER": "sam", "LOGNAME": "sam", "HOME": "/home/sam", "SHELL": "/bin/zsh"}},
		{"User=nobody", system{goos: "linux", root: root, uid: 65534, name: "nobody"}, "/nonexistent",
			map[string]string{"USER": "nobody", "LOGNAME": "nobody"}},
		{"no User=", system{goos: "linux", root: root, uid: 0, name: "root"}, "/root",
			map[string]string{"USER": "root"}},
	} {
		c := shell.clone()
		c.Env["HOME"] = tc.home
		n, _ := systemdContext(c, tc.s)
		want := map[string]string{"PATH": systemdPath, "LANG": "de_DE.UTF-8", "LC_TIME": "en_GB.UTF-8"}
		for k, v := range tc.want {
			want[k] = v
		}
		if len(n.Env) != len(want) {
			t.Errorf("%s: got %v, want %v", tc.name, n.Env, want)
		}
		for k, v := range want {
			if n.Env[k] != v {
				t.Errorf("%s: %s = %q, want %q", tc.name, k, n.Env[k], v)
			}
		}
		if n.Cwd != "/" || n.TTY != [3]bool{} || n.Umask != 0o022 || n.NoFile != 1024 {
			t.Errorf("%s: folder %s, terminal %v, umask %03o, open files %d", tc.name, n.Cwd, n.TTY, n.Umask, n.NoFile)
		}
	}
	c := shell.clone()
	c.Argv, c.Script = nil, "true"
	if n, _ := systemdContext(c, system{goos: "linux", root: root, uid: 0}); n.Env["SHELL"] != "/bin/sh" {
		t.Errorf("-c must run with /bin/sh, got %q", n.Env["SHELL"])
	}
}

func TestParseShowEnvironment(t *testing.T) {
	got := parseShowEnvironment("LANG=C.UTF-8\nPATH=/usr/bin\nSPACE=$'a b'\nODD=$'a\\nb'\n")
	if len(got) != 3 || got["PATH"] != "/usr/bin" || got["SPACE"] != "a b" {
		t.Errorf("got %v", got)
	}
}

func TestSystemdUnitLines(t *testing.T) {
	needsUnix(t, "systemd")
	script := Context{Script: "x"}
	for _, tc := range []struct {
		f     Factor
		fixed Context
		want  string
	}{
		{Factor{Kind: "cwd", Good: ptr("/srv/50% done")}, Context{}, "WorkingDirectory=/srv/50%% done"},
		{Factor{Kind: "cwd", Good: ptr(`/srv/a\`)}, Context{}, "cannot hold this folder"},
		{Factor{Kind: "umask", Good: ptr("002")}, Context{}, "UMask=0002"},
		{Factor{Kind: "nofile", Good: ptr("unlimited")}, Context{}, "LimitNOFILE=infinity"},
		{Factor{Kind: "stack"}, Context{Limits: Limits{Stack: &Limit{Value: 1 << 20}}}, "LimitSTACK=1048576"},
		{Factor{Kind: "env", Name: "EXTRA"}, Context{}, "UnsetEnvironment=EXTRA"},
		{Factor{Kind: "env", Name: "API_TOKEN", Good: ptr("abc123")}, Context{}, "EnvironmentFile="},
		{Factor{Kind: "env", Name: "SHELL", Good: ptr("/bin/bash")}, script, "ExecStart=/bin/bash -c"},
	} {
		got := fix(tc.f, "systemd", tc.fixed, "")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s %s: got %q, want %q", tc.f.Kind, tc.f.Name, got, tc.want)
		}
		if strings.Contains(got, "abc123") {
			t.Errorf("the secret is printed: %q", got)
		}
	}
}

// The real program, from a shell to a service.
func TestSystemdCommand(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd runs only on Linux")
	}
	cases := []struct {
		name  string
		files map[string]string
		side  side
		args  []string
		code  int
		want  []string
	}{
		{"reads a file next to it",
			map[string]string{"proj/job.sh": "#!/bin/sh\ncat config.txt\n", "proj/config.txt": "x"},
			side{cwd: "proj"}, []string{"systemd", "--yes", "--", "./job.sh"}, 1,
			[]string{"it runs in / instead of @/proj", "WorkingDirectory=@/proj", "ExecStart=@/proj/job.sh"}},
		{"a program in a folder of your own",
			map[string]string{"bin/faketool": "#!/bin/sh\necho hi\n", "job.sh": "#!/bin/sh\nfaketool\n"},
			side{env: []string{"PATH=@/bin:/usr/bin:/bin"}}, []string{"systemd", "--yes", "--", "./job.sh"}, 1,
			[]string{"so `faketool` is not found", `Environment="PATH=`}},
		{"no #! line",
			map[string]string{"job.sh": "true\n"},
			side{}, []string{"systemd", "--yes", "--", "./job.sh"}, 1,
			[]string{"systemd cannot start @/job.sh, because it has no #! line"}},
		{"a variable of your own",
			map[string]string{"job.sh": "#!/bin/sh\n[ \"$FAKEMODE\" = on ]\n"},
			side{env: []string{"FAKEMODE=on"}}, []string{"systemd", "--yes", "--", "./job.sh"}, 1,
			[]string{"FAKEMODE is not set", `Environment="FAKEMODE=on"`}},
		{"nothing to change",
			map[string]string{"job.sh": "#!/bin/sh\ntrue\n"},
			side{}, []string{"systemd", "--yes", "--", "./job.sh"}, 0,
			[]string{"It works there too"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := newBox(t)
			for name, body := range tc.files {
				b.write(name, body)
			}
			out, code := b.whynot(tc.side, tc.args...)
			if code != tc.code {
				t.Errorf("exit %d, want %d", code, tc.code)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, strings.ReplaceAll(w, "@", b.dir)) {
					t.Errorf("missing %q", w)
				}
			}
			t.Log("\n" + out)
		})
	}
}
