package main

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/creack/pty"
)

var self string

// built is the folder of a program that tests build and share. See windows_test.go.
var built string

// The test binary doubles as whynot itself, so tests use the real program.
func TestMain(m *testing.M) {
	self, _ = os.Executable()
	if os.Getenv("WHYNOT_TEST_MAIN") == "1" {
		os.Exit(run(os.Args[1:]))
	}
	code := m.Run()
	os.RemoveAll(built)
	os.Exit(code)
}

type side struct {
	env   []string
	cwd   string // relative to the case folder
	setup string // shell code run first, for umask and ulimit
	tty   bool
}

type box struct {
	t   *testing.T
	dir string
}

func newBox(t *testing.T) box {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return box{t, d}
}

func (b box) write(name, body string) {
	b.t.Helper()
	p := filepath.Join(b.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		b.t.Fatal(err)
	}
}

const onWindows = filepath.Separator == '\\'

// needsUnix skips a test on Windows, which does not have what it needs.
func needsUnix(t testing.TB, what string) {
	t.Helper()
	if onWindows {
		t.Skip("needs " + what)
	}
}

func (b box) whynot(s side, args ...string) (string, int) {
	b.t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{"-c", s.setup + "\nexec \"$0\" \"$@\"", self}, args...)...)
	if onWindows {
		if s.setup != "" || s.tty || has([]string{"record", "cron", "ci", "ssh", "sudo"}, args[0]) {
			needsUnix(b.t, "a Unix shell or program to run")
		}
		cmd = exec.Command(self, args...)
	}
	cmd.Dir = filepath.Join(b.dir, s.cwd)
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "WHYNOT_DIR=" + b.dir + "/store", "HOME=" + b.dir}
	hasPath := false
	for _, e := range s.env {
		e = strings.ReplaceAll(e, "@/", b.dir+"/")
		hasPath = hasPath || strings.HasPrefix(e, "PATH=")
		cmd.Env = append(cmd.Env, e)
	}
	if !hasPath {
		cmd.Env = append(cmd.Env, "PATH=/usr/bin:/bin")
	}
	var out bytes.Buffer
	if s.tty {
		f, err := pty.Start(cmd)
		if err != nil {
			b.t.Fatal(err)
		}
		_, _ = io.Copy(&out, f)
		_ = cmd.Wait()
	} else {
		cmd.Stdout, cmd.Stderr = &out, &out
		_ = cmd.Run()
	}
	return out.String(), cmd.ProcessState.ExitCode()
}

// Everyday differences that have nothing to do with the failure.
var clutter = []string{"EDITOR=vim", "TERM_PROGRAM=iTerm", "LSCOLORS=abc", "PAGER=less", "COLORTERM=truecolor", "XPC_FLAGS=0x0", "NVM_BIN=/x", "FOO=1", "BAR=2", "BAZ=3"}

// needsPlainSh skips a test about bash syntax where sh knows that syntax too,
// such as on Fedora and Alpine.
func needsPlainSh(t *testing.T) {
	if exec.Command("sh", "-c", "cat <(echo hi)").Run() == nil {
		t.Skip("sh here knows bash syntax")
	}
}

func TestTenFailures(t *testing.T) {
	cases := []struct {
		name      string
		files     map[string]string
		good, bad side
		args      []string
		want      []string
	}{
		{"01 program is in a folder missing from PATH",
			map[string]string{"job.sh": "#!/bin/sh\nset -e\nfakedump > /dev/null\n", "tools/fakedump": "#!/bin/sh\necho ok\n"},
			side{env: []string{"PATH=/usr/bin:/bin:/usr/local/games:@/tools:/opt/none"}}, side{},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "PATH is missing @/tools, so `fakedump` is not found"}},
		{"02 script uses a relative file and starts in another folder",
			map[string]string{"proj/job.sh": "#!/bin/sh\ncat config.txt\n", "proj/config.txt": "x"},
			side{cwd: "proj"}, side{},
			[]string{"-c", "@/proj/job.sh"},
			[]string{"1 causes the failure", "it runs in @ instead of @/proj", "cd @/proj"}},
		{"03 bash syntax run by sh",
			nil,
			side{env: []string{"SHELL=/bin/bash"}}, side{env: []string{"SHELL=/bin/sh"}},
			[]string{"-c", "cat <(echo hi)"},
			[]string{"1 causes the failure", "the command runs with /bin/sh where it fails, but /bin/bash where it works", "This is bash syntax, but sh ran it", "export SHELL=/bin/bash"}},
		{"04 variable only set in the shell profile",
			map[string]string{"job.sh": "#!/bin/sh\nset -u\necho \"$REPORT_REGION\"\n"},
			side{env: []string{"REPORT_REGION=eu-west-1"}}, side{},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "REPORT_REGION is not set where it fails", "export REPORT_REGION=eu-west-1"}},
		{"05 different time zone",
			map[string]string{"job.sh": "#!/bin/sh\n# 1767225600 is midnight UTC on Jan 1 2026\nd=$(date -d @1767225600 +%Y 2>/dev/null || date -r 1767225600 +%Y)\n[ \"$d\" = 2025 ] || { echo \"wrong year $d\" >&2; exit 3; }\n"},
			side{env: []string{"TZ=EST5"}}, side{env: []string{"TZ=UTC"}},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "TZ is UTC where it fails, but EST5 where it works"}},
		{"06 command needs a terminal",
			nil,
			side{tty: true}, side{},
			[]string{"--", "stty", "size"},
			[]string{"1 causes the failure", "there is no terminal where it fails"}},
		{"07 umask makes a private file readable by others",
			map[string]string{"job.sh": "#!/bin/sh\nrm -f key; echo secret > key\ncase $(ls -l key) in -rw-------*) ;; *) echo 'key: permissions are too open' >&2; exit 1;; esac\n"},
			side{setup: "umask 077"}, side{setup: "umask 022"},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "umask is 022 where it fails, but 077 where it works"}},
		{"08 an older version of a program comes first",
			map[string]string{"old/tool": "#!/bin/sh\necho 1\n", "new/tool": "#!/bin/sh\necho 2\n", "job.sh": "#!/bin/sh\n[ \"$(tool)\" = 2 ] || { echo 'tool is too old' >&2; exit 1; }\n"},
			side{env: []string{"PATH=@/new:@/old:/usr/bin:/bin"}}, side{env: []string{"PATH=@/old:/usr/bin:/bin"}},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "PATH needs @/new first"}},
		{"09 two problems at once",
			map[string]string{"tools/fakedump": "#!/bin/sh\necho ok\n", "job.sh": "#!/bin/sh\nset -eu\necho \"$DB_REGION\"\nfakedump\n"},
			side{env: []string{"PATH=/usr/bin:/bin:@/tools", "DB_REGION=x"}}, side{},
			[]string{"--", "./job.sh"},
			[]string{"2 together cause the failure", "PATH is missing @/tools", "DB_REGION is not set where it fails"}},
		{"10 open-file limit is too low",
			map[string]string{"job.sh": "#!/bin/sh\n[ \"$(ulimit -n)\" -ge 200 ] || { echo 'Too many open files' >&2; exit 1; }\n"},
			side{setup: "ulimit -Sn 256"}, side{setup: "ulimit -Sn 64"},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "open-file limit is 64 where it fails, but 256 where it works"}},
		{"11 extra: a variable that only CI sets",
			map[string]string{"job.sh": "#!/bin/sh\n[ -z \"$CI\" ] || { echo 'warnings are errors in CI' >&2; exit 1; }\n"},
			side{}, side{env: []string{"CI=true"}},
			[]string{"--", "./job.sh"},
			[]string{"1 causes the failure", "CI is set where it fails (true), but not where it works"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(c.name, "run by sh") {
				needsPlainSh(t)
			}
			b := newBox(t)
			for n, body := range c.files {
				b.write(n, body)
			}
			args := []string{"record"}
			for _, a := range c.args {
				args = append(args, strings.ReplaceAll(a, "@/", b.dir+"/"))
			}
			c.good.env = append(c.good.env, clutter...)
			if out, code := b.whynot(c.good, args...); code != 0 {
				t.Fatalf("the good run should pass, got %d:\n%s", code, out)
			}
			if out, code := b.whynot(c.bad, args...); code == 0 {
				t.Fatalf("the bad run should fail:\n%s", out)
			}
			out, code := b.whynot(side{}, "explain", "--yes")
			if code != 0 {
				t.Errorf("explain exit %d", code)
			}
			for _, w := range c.want {
				if w = strings.ReplaceAll(w, "@", b.dir); !strings.Contains(out, w) {
					t.Errorf("missing %q", w)
				}
			}
			t.Log("\n" + out)
		})
	}
}

// Cases where the honest answer is that whynot does not know.
func TestDoesNotGuess(t *testing.T) {
	record := func(b box, s side) int {
		_, code := b.whynot(s, "record", "--", "./job.sh")
		return code
	}
	t.Run("cause is a file", func(t *testing.T) {
		t.Parallel()
		b := newBox(t)
		b.write("job.sh", "#!/bin/sh\ntest -f data\n")
		record(b, side{})
		b.write("data", "")
		record(b, side{env: clutter})
		out, code := b.whynot(side{}, "explain", "--yes")
		if code != 3 || !strings.Contains(out, "Not explained") {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
	t.Run("random failure", func(t *testing.T) {
		t.Parallel()
		b := newBox(t)
		// Passes and fails in turn, whatever the setup.
		b.write("job.sh", "#!/bin/sh\nif [ -f flip ]; then rm flip; exit 1; else touch flip; fi\n")
		record(b, side{env: clutter})
		record(b, side{})
		out, code := b.whynot(side{}, "explain", "--yes")
		if code != 3 || strings.Contains(out, "Proof") {
			t.Errorf("exit %d\n%s", code, out)
		}
	})
	t.Run("never runs without permission", func(t *testing.T) {
		t.Parallel()
		b := newBox(t)
		b.write("job.sh", "#!/bin/sh\necho x >> runs\n[ -n \"$FOO\" ]\n")
		record(b, side{env: clutter})
		record(b, side{})
		if _, code := b.whynot(side{}, "explain"); code != 2 {
			t.Errorf("exit %d, want 2", code)
		}
		if _, code := b.whynot(side{}, "explain", "--list"); code != 0 {
			t.Errorf("--list exit %d", code)
		}
		if n, _ := os.ReadFile(b.dir + "/runs"); len(n) != 4 {
			t.Errorf("command ran %d times, want 2", len(n)/2)
		}
	})
}

func TestSecretsStayOut(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\necho \"using $API_TOKEN\" >&2\n[ -n \"$API_TOKEN\" ]\n")
	secret := []string{"API_TOKEN=hunter2hunter2", "DB=postgres://me:pa55word@host/x"}
	b.whynot(side{env: secret}, "record", "--", "./job.sh")
	b.whynot(side{}, "record", "--", "./job.sh")
	files, _ := filepath.Glob(b.dir + "/store/*.json")
	if len(files) != 2 {
		t.Fatalf("%d recordings", len(files))
	}
	for _, f := range files {
		body, _ := os.ReadFile(f)
		if strings.Contains(string(body), "hunter2") || strings.Contains(string(body), "pa55word") {
			t.Errorf("secret saved in %s", f)
		}
		if st, _ := os.Stat(f); st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", st.Mode())
		}
	}
	out, code := b.whynot(side{env: secret}, "explain", "--yes")
	if code != 0 || !strings.Contains(out, "API_TOKEN is not set where it fails") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if strings.Contains(out, "hunter2") {
		t.Errorf("secret printed:\n%s", out)
	}
}

func TestRecordIsTransparent(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("noshebang", "echo out; echo err >&2; exit 7\n")
	out, code := b.whynot(side{}, "record", "--", "./noshebang")
	if code != 7 || !strings.Contains(out, "out\n") || !strings.Contains(out, "err\n") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if _, code := b.whynot(side{}, "record", "--", "no-such-program"); code != 127 {
		t.Errorf("exit %d, want 127", code)
	}
}

func TestCronCommand(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("proj/job.sh", "#!/bin/sh\nset -e\ncat config.txt\nfakedump\n")
	b.write("proj/config.txt", "x")
	b.write("tools/fakedump", "#!/bin/sh\necho ok\n")
	s := side{cwd: "proj", env: append([]string{"PATH=/usr/bin:/bin:@/tools"}, clutter...)}
	out, code := b.whynot(s, "cron", "--yes", "--", "./job.sh")
	for _, w := range []string{"2 together cause", "PATH is missing " + b.dir + "/tools", "instead of " + b.dir + "/proj", "crontab"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q", w)
		}
	}
	t.Logf("exit %d\n%s", code, out)
	if out, code := b.whynot(side{}, "cron", "--yes", "--", "true"); !strings.Contains(out, "It works") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestTimeoutKillsChildren(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\n[ -n \"$FOO\" ] || { sleep 300 & echo $! >> pids; wait; }\n")
	out, _ := b.whynot(side{env: clutter}, "cron", "--yes", "--timeout", "1s", "--", b.dir+"/job.sh")
	if !strings.Contains(out, "FOO is not set") || !strings.Contains(out, "hangs") {
		t.Error(out)
	}
	pids, _ := os.ReadFile(b.dir + "/pids")
	if len(pids) == 0 {
		t.Fatal("test did not start any children")
	}
	for _, p := range strings.Fields(string(pids)) {
		state, _ := exec.Command("ps", "-o", "stat=", "-p", p).Output()
		if s := strings.TrimSpace(string(state)); s != "" && !strings.HasPrefix(s, "Z") {
			t.Errorf("child %s still running (%s)", p, s)
		}
	}
}

func TestDdmin(t *testing.T) {
	all := make([]int, 60)
	for i := range all {
		all[i] = i
	}
	search := func(size int, want []int) (runs, repeated int) {
		tried := map[string]bool{}
		got := ddmin(all[:size], func(s []int) bool {
			runs++
			tried[fmt.Sprint(s)] = true
			n := 0
			for _, x := range s {
				for _, w := range want {
					if x == w {
						n++
					}
				}
			}
			return n == len(want)
		})
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		return runs, runs - len(tried)
	}
	for _, want := range [][]int{{0}, {59}, {3, 41}, {1, 2, 58}} {
		runs, repeated := search(60, want)
		if repeated > 0 {
			t.Errorf("%v: %d of %d runs were repeats", want, repeated, runs)
		}
		t.Log(fmt.Sprint(want), "took", runs, "runs")
	}

	// Causes in random places, but the same ones every time.
	random := rand.New(rand.NewPCG(42, 0))
	for causes := 1; causes <= 3; causes++ {
		runs, repeated := 0, 0
		for range 300 {
			want := random.Perm(40)[:causes]
			slices.Sort(want)
			r, again := search(40, want)
			runs, repeated = runs+r, repeated+again
		}
		if repeated > 0 {
			t.Errorf("with %d of 40 as the cause: %d of %d runs were repeats", causes, repeated, runs)
		}
		t.Logf("with %d of 40 as the cause: %.1f runs on average", causes, float64(runs)/300)
	}
}

func TestOtherMachine(t *testing.T) {
	needsUnix(t, "folders without a drive")
	good := Snapshot{Host: "mac", OS: "darwin", Context: Context{Argv: []string{"x"}, Cwd: "/", Env: map[string]string{"PATH": "/usr/bin", "TZ": "EST", "HOME": "/Users/a"}}}
	bad := Snapshot{Host: "ci", OS: "linux", Context: Context{Argv: []string{"x"}, Cwd: "/no/such/dir", Env: map[string]string{"PATH": "/no/such/bin", "TZ": "UTC", "HOME": "/home/r"}}}
	g, b, factors, untested, _ := compare(good, bad, "mac", nil, false)
	if len(factors) != 1 || factors[0].Name != "TZ" {
		t.Errorf("factors: %+v", factors)
	}
	if b.Env["PATH"] != g.Env["PATH"] || b.Cwd != "/" || b.Env["HOME"] != "/Users/a" {
		t.Errorf("machine-specific values were not replaced: %+v", b)
	}
	if len(untested) < 2 {
		t.Errorf("untested: %v", untested)
	}
}

func TestListMachineDifferences(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	good := Snapshot{Version: 1, Host: "box", OS: "linux", Arch: "amd64",
		Context: Context{Argv: []string{"x"}, Env: map[string]string{"HOME": "/home/a"}}}
	if _, err := good.save(filepath.Join(b.dir, "good.json")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ host, os, arch string }{
		{"box", "darwin", "amd64"}, {"box", "linux", "arm64"}, {"ci", "linux", "amd64"}, {"box", "linux", "amd64"},
	} {
		bad := Snapshot{Version: 1, Host: tc.host, OS: tc.os, Arch: tc.arch, ExitCode: 1,
			Context: Context{Argv: []string{"x"}, Env: map[string]string{"HOME": "/home/a"}}}
		if _, err := bad.save(filepath.Join(b.dir, "bad.json")); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"diff"}, {"explain", "--list"}} {
			out, code := b.whynot(side{}, append(args, "good.json", "bad.json")...)
			different := tc.host != good.Host || tc.os != good.OS || tc.arch != good.Arch
			if !different {
				if code != 0 || out != "No differences found.\n" {
					t.Errorf("%v %+v: exit %d\n%q", args, tc, code, out)
				}
				continue
			}
			if code != 0 || strings.Contains(out, "No differences found") ||
				strings.Contains(out, "good.json") || strings.Contains(out, "works") ||
				!strings.HasPrefix(out, "Differences whynot cannot switch:\n  - machine: ") {
				t.Errorf("%v %+v: exit %d\n%q", args, tc, code, out)
			}
		}
	}
	bad := Snapshot{Version: 1, Host: "box", OS: "darwin", Arch: "amd64", ExitCode: 1,
		Context: Context{Argv: []string{"x"}, Env: map[string]string{"HOME": "/home/b"}}}
	if _, err := bad.save(filepath.Join(b.dir, "bad.json")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"diff"}, {"explain", "--list"}} {
		out, code := b.whynot(side{}, append(args, "good.json", "bad.json")...)
		if code != 0 || !strings.Contains(out, "/home/a") || !strings.Contains(out, "/home/b") ||
			!strings.Contains(out, "\nDifferences whynot cannot switch:\n  - machine: ") {
			t.Errorf("%v different HOME: exit %d\n%q", args, code, out)
		}
	}
	archBad := Snapshot{Version: 1, Host: "box", OS: "linux", Arch: "arm64", ExitCode: 1,
		Context: Context{Argv: []string{"x"}, Env: map[string]string{"HOME": "/home/a"}}}
	_, _, _, untested, _ := compare(good, archBad, "box", nil, false)
	if !strings.Contains(strings.Join(untested, "\n"), "machine:") {
		t.Errorf("compare raw=false arch-only diff: untested=%v", untested)
	}
}

func TestPrintedValuesAreSafe(t *testing.T) {
	if s := clean("a\033[31mb\x07", 50); strings.ContainsAny(s, "\033\x07") {
		t.Errorf("%q", s)
	}
	needsUnix(t, "quotes for a Unix shell")
	if s := shellQuote("a'b c"); s != `'a'\''b c'` {
		t.Error(s)
	}
}
