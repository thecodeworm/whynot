package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Made-up secrets, put together here so that scanners do not report this file.
var fakeSecrets = map[string]string{
	"MYSQL_PWD":          "pw1secret",
	"DOCKER_AUTH_CONFIG": "pw2secret",
	"SLACK_URL":          "https://hooks.slack" + ".com/services/T0/B0/pw3secret",
	"STRIPE":             "sk_" + "live_pw4secret4444444",
	"API_TOKEN":          "pw5secret",
	"CURL_ARGS":          "-H X:pw5secret",
	"ERRORS_TO":          "https://pw6secret0123456789abcdef@errors.example.com/1",
	"HEADER":             "Bearer pw7secret77",
}

func TestMoreSecretsAreHidden(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	var env []string
	for k, v := range fakeSecrets {
		env = append(env, k+"="+v)
	}
	env = append(env, "SSH_AUTH_SOCK=/tmp/agent.1", "KEYBOARD=us", "MODE=production", "STAGE_KEY=production")
	out, _ := b.whynot(side{env: env}, "env")
	if strings.Contains(out, "secret") {
		t.Error(out)
	}
	for _, w := range []string{"SSH_AUTH_SOCK=/tmp/agent.1", "KEYBOARD=us", "MODE=production"} {
		if !strings.Contains(out, w) {
			t.Errorf("%s should be shown\n%s", w, out)
		}
	}
	// Neither the difference nor the fix may show a value that was hidden.
	b.write("job.sh", "#!/bin/sh\n[ -n \"$CURL_ARGS\" ]\n")
	b.whynot(side{env: env}, "record", "-o", "good.json", "--", "./job.sh")
	b.whynot(side{env: []string{"API_TOKEN=pw5secret"}}, "record", "-o", "bad.json", "--", "./job.sh")
	for _, s := range []side{{env: env}, {}} {
		for _, args := range [][]string{{"explain", "--yes"}, {"explain", "--yes", "--json"}, {"explain", "--list"}, {"diff"}} {
			out, code := b.whynot(s, append(args, "good.json", "bad.json")...)
			if code != 0 || strings.Contains(out, "secret\"") || strings.Contains(out, "pw5secret") || strings.Contains(out, hiddenValue) {
				t.Errorf("%v: exit %d\n%s", args, code, out)
			}
		}
	}
}

func TestSecretsInErrorsAreNotSaved(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\necho 'using ghp_0123456789abcdefghijABCDEFGHIJ' >&2\necho 'password=swordfish99' >&2\necho 'get-token: command not found' >&2\nexit 1\n")
	b.whynot(side{}, "record", "-o", "r.json", "--", "./job.sh")
	saved, _ := os.ReadFile(b.dir + "/r.json")
	if strings.Contains(string(saved), "ghp_") || strings.Contains(string(saved), "swordfish") || !strings.Contains(string(saved), "get-token: command not found") {
		t.Errorf("%s", saved)
	}
	for _, args := range [][]string{{"cron", "--yes"}, {"cron", "--yes", "--json"}} {
		if out, _ := b.whynot(side{}, append(args, "--", b.dir+"/job.sh")...); strings.Contains(out, "ghp_") || strings.Contains(out, "swordfish") {
			t.Error(out)
		}
	}
	if out, _ := b.whynot(side{}, "record", "-o", "x.json", "--", "true", "ghp_0123456789abcdefghijABCDEFGHIJ"); !strings.Contains(out, "careful") {
		t.Error("no warning about a secret in the command")
	}
	if out, _ := b.whynot(side{env: []string{"DB_PASS=abc12345xyz"}}, "record", "-o", "x.json", "--", "true", "-pabc12345xyz"); !strings.Contains(out, "careful") {
		t.Error("no warning about a variable's secret in the command")
	}
	if out, _ := b.whynot(side{}, "record", "-o", "x.json", "--", "true", "plain", "words"); strings.Contains(out, "careful") {
		t.Error("warned about nothing")
	}
	if out, _ := b.whynot(side{}, "record", "-o", "x.json", "-c", `true --token "$TOKEN" password=${PW}`); strings.Contains(out, "careful") {
		t.Error("warned about the name of a variable")
	}
	var half tail
	_, _ = half.Write([]byte("start-of-a-secret" + strings.Repeat("x", tailSize-4) + "\nlast\n"))
	if half.String() != "last\n" {
		t.Errorf("half a line was kept: %d bytes", len(half.String()))
	}
}

// A long command must not hide its end from the person who says yes.
func TestQuestionShowsEverything(t *testing.T) {
	needsUnix(t, "a terminal")
	t.Parallel()
	b := newBox(t)
	long := strings.Repeat("a", 500)
	b.whynot(side{env: []string{"FOO=1"}}, "record", "-o", "g.json", "--", "true", long, "GOOD_END")
	b.whynot(side{}, "record", "-o", "b.json", "--", "false", long, "BAD_END")
	s, err := os.ReadFile(b.dir + "/b.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(s, &m); err != nil {
		t.Fatal(err)
	}
	m["host"] = "somewhere-else"
	s, _ = json.Marshal(m)
	b.write("b.json", string(s))
	cmd := exec.Command(self, "explain", "g.json", "b.json")
	cmd.Dir = b.dir
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
	f, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("n\n")
	var out bytes.Buffer
	_, _ = io.Copy(&out, f)
	_ = cmd.Wait()
	for _, w := range []string{"GOOD_END", "BAD_END", "another machine", "Nothing was run"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("missing %q\n%s", w, out.String())
		}
	}
}

func TestStrangeRecordingsAreRefused(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	for _, env := range []string{`"env":{"A\u001b[31mB":"x"}`, `"env":{"A=B":"x"}`, `"env":{"":"x"}`, `"env":{}},"redacted":["A\nB"],"x":{`} {
		b.write("r.json", `{"version":1,"context":{"argv":["true"],"cwd":"/",`+env+`}}`)
		if out, code := b.whynot(side{}, "diff", "r.json"); code != 2 || strings.Contains(out, "\x1b") {
			t.Errorf("%s: exit %d\n%s", env, code, out)
		}
	}
	// Values can be anything, so they are cleaned where they are shown.
	p := printer{io.Discard, false}
	bad := "\x1b[31m\u202e"
	for _, f := range []Factor{
		{Kind: "env", Name: "SHELL", Good: ptr(bad), Bad: ptr(bad)}, {Kind: "env", Name: "PATH", Good: ptr(bad), Add: []string{bad}},
		{Kind: "env", Name: "PATH", Good: ptr(bad), Bad: ptr(bad)}, {Kind: "env", Name: "X", Good: ptr(bad)}, {Kind: "env", Name: "X", Bad: ptr(bad)},
		{Kind: "cwd", Name: "folder", Good: ptr(bad), Bad: ptr(bad)}, {Kind: "command", Name: "command", Good: ptr(bad), Bad: ptr(bad)},
	} {
		for _, place := range []string{"cron", "ssh", "github", "clean-ci", "systemd", "terminal"} {
			s := p.cause(f, "", place, false) + fix(f, place, Context{Env: map[string]string{"PATH": bad}}, "")
			if strings.ContainsAny(s, "\x1b\u202e") {
				t.Errorf("%s in %s: %q", f.Kind, place, s)
			}
		}
	}
	needsUnix(t, "systemd")
	if s := fix(Factor{Kind: "env", Name: "F", Good: ptr("%d")}, "systemd", Context{}, ""); !strings.Contains(s, "F=%%d") {
		t.Error(s)
	}
}

// Whatever signals the command would ignore without whynot, it must ignore
// with it, and no others.
func TestRecordKeepsSignals(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	t.Parallel()
	b := newBox(t)
	const show = "grep -E '^Sig(Ign|Blk)' /proc/self/status"
	for _, before := range []string{"", "trap '' HUP; ", "trap '' INT; "} {
		run := func(args string) string {
			cmd := exec.Command("/bin/sh", "-c", before+"exec "+args)
			cmd.Dir = b.dir
			cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			return string(out)
		}
		plain, recorded := run(show), run(self+" record -o r.json -- "+show)
		if plain != recorded || plain == "" {
			t.Errorf("%q: without whynot\n%swith whynot\n%s", before, plain, recorded)
		}
	}
}

func TestSmallTraps(t *testing.T) {
	needsUnix(t, "/bin/sh")
	t.Parallel()
	b := newBox(t)
	// A folder that is gone must not stop the command from running.
	cmd := exec.Command("/bin/sh", "-c", "mkdir gone; cd gone; rmdir ../gone; exec \"$0\" record -o ../r.json -- echo ran", self)
	cmd.Dir = b.dir
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "PWD=" + b.dir}
	if out, err := cmd.Output(); err != nil || string(out) != "ran\n" {
		t.Errorf("%v %q", err, out)
	}
	for _, args := range [][]string{{"--max-runs", "0"}, {"--max-runs", "-3"}, {"--timeout", "-5s"}} {
		if out, code := b.whynot(side{}, append(append([]string{"cron", "--yes"}, args...), "--", "true")...); code != 2 {
			t.Errorf("%v: exit %d\n%s", args, code, out)
		}
	}
	// Glob characters in the folder that holds the recordings.
	odd := side{env: []string{"WHYNOT_DIR=" + b.dir + "/a[b"}}
	b.whynot(odd, "record", "--", "true")
	if out, _ := b.whynot(odd, "list"); !strings.Contains(out, "pass") {
		t.Error(out)
	}
	if out, _ := b.whynot(odd, "clean"); !strings.Contains(out, "Deleted 1") {
		t.Error(out)
	}
	// Reading a named pipe would wait forever.
	if out, err := exec.Command("mkfifo", "-m", "755", b.dir+"/pipe").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	done := make(chan bool)
	go func() {
		c := Context{Argv: []string{b.dir + "/pipe"}, Env: map[string]string{}, Cwd: b.dir}
		checkScript(c)
		noShebang(c)
		done <- true
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("waits for a named pipe")
	}
}

func TestSlowStartupFile(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("needs zsh")
	}
	t.Parallel()
	b := newBox(t)
	b.write(".zshenv", "sleep 60\n")
	start := time.Now()
	b.whynot(side{env: []string{"SHELL=" + zsh}}, "ssh", "--list", "--", "true")
	if took := time.Since(start); took > 30*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestPermissionClue(t *testing.T) {
	needsUnix(t, "files with modes")
	b := newBox(t)
	b.write("locked", "x")
	b.write("folder/x", "")
	b.write("script.sh", "")
	for p, mode := range map[string]os.FileMode{"locked": 0o400, "folder": 0o500, "script.sh": 0o644} {
		if err := os.Chmod(filepath.Join(b.dir, p), mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(b.dir, "folder"), 0o700) })
	cases := map[string]string{
		"sh: ./script.sh: Permission denied":             "`./script.sh` may not be run as a program",
		"sh: nothing/x: Permission denied":               "",
		"all good":                                       "",
		"git@github.com: Permission denied (publickey).": "",
		"scp: script.sh: Permission denied":              "",
	}
	if os.Geteuid() != 0 { // root may write anywhere
		cases["sh: 1: cannot create locked: Permission denied"] = "the file `locked` is yours, but its permissions (400)"
		cases["touch: cannot touch 'folder/new': Permission denied"] = "the folder `folder` is yours, but its permissions (500)"
		cases["PermissionError: [Errno 13] Permission denied: 'folder/new'"] = "the folder `folder`"
		cases["Error: EACCES: permission denied, open 'locked'"] = "the file `locked`"
		cases["zsh: permission denied: locked"] = "the file `locked`"
		cases["sh: /etc/hosts: Permission denied"] = "the file `/etc/hosts` belongs to root, and this ran as "
		cases["sh: /etc/new-file: Permission denied"] = "the folder `/etc` belongs to root"
		cases["sh: 1: cannot create /etc/hosts: Permission denied"] = "the file `/etc/hosts` belongs to root, and this ran as "
		cases["rm: cannot remove 'folder/x': Permission denied"] = "the folder `folder` is yours"
		cases["chown: changing ownership of 'script.sh': Operation not permitted"] = "only root may give a file"
		cases["chown: script.sh: Operation not permitted"] = "only root may give a file"
		cases["date: cannot set date: Operation not permitted"] = "only root may set the clock"
		cases["tool: script.sh: Operation not permitted"] = ""
	}
	for output, want := range cases {
		if got := permissionClue(output, b.dir, 1); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

func TestMacPrivacyClue(t *testing.T) {
	needsUnix(t, "macPrivacyClue")
	cases := map[string]string{
		"ls: /Users/alice/Documents: Operation not permitted":                          "Documents",
		"ls: /Users/alice/Desktop/notes.txt: Operation not permitted":                  "Desktop",
		"cat: /Users/alice/Downloads/a.txt: Operation not permitted":                   "Downloads",
		"zsh: operation not permitted: /Users/alice/Documents":                         "Documents",
		"PermissionError: [Errno 1] Operation not permitted: '/Users/alice/Documents'": "Documents",
		"Error: EPERM: operation not permitted, open '/Users/alice/Downloads/a.txt'":   "Downloads",
		"ls: /tmp/Documents: Operation not permitted":                                  "",
		"ls: /Users/alice/Documents2: Operation not permitted":                         "",
		"tool: script.sh: Operation not permitted":                                     "",
		"ls: /Users/alice/Documents: Permission denied":                                "",
	}
	for output, wantFolder := range cases {
		got := macPrivacyClue(output, "/tmp")
		if wantFolder == "" {
			if got != "" {
				t.Errorf("%q: got %q, want empty", output, got)
			}
			continue
		}
		for _, want := range []string{wantFolder, "System Settings", "Privacy & Security", "Full Disk Access", "every cron job", "moving the files"} {
			if !strings.Contains(got, want) {
				t.Errorf("%q: missing %q in %q", output, want, got)
			}
		}
	}
	got := permissionClue("ls: /Users/alice/Documents: Operation not permitted", "/", 1)
	if runtime.GOOS == "darwin" {
		if !strings.Contains(got, "Full Disk Access") {
			t.Errorf("darwin: got %q", got)
		}
	} else if got != "" {
		t.Errorf("non-darwin: got %q, want empty", got)
	}
}

// A program that nobody may run is not about who owns it.
func TestNotAProgram(t *testing.T) {
	needsUnix(t, "files with modes")
	if os.Geteuid() == 0 {
		t.Skip("needs a file of another account")
	}
	got := permissionClue("sh: 1: /etc/hosts: Permission denied", "/", 126)
	if !strings.HasPrefix(got, "the file `/etc/hosts` may not be run as a program") || !strings.Contains(got, "It belongs to root, so this account cannot do that") || strings.Contains(got, "sudo") {
		t.Error(got)
	}
	// Without the exit code it can be either, so both are named.
	got = permissionClue("sh: 1: /etc/hosts: Permission denied", "/", 1)
	if !strings.Contains(got, "may not change it") || !strings.Contains(got, "not set to run as a program") {
		t.Error(got)
	}
}

// Nothing in a recording or in a command's output may crash whynot or get
// control characters onto the screen.
func FuzzRecording(f *testing.F) {
	f.Add([]byte(`{"version":1,"host":"a","context":{"argv":["x"],"cwd":"/","env":{"A":"1","PATH":"/a:/b"},"tty":[true]}}`), "cat: a/b: No such file or directory\ndate: illegal option -- d")
	f.Add([]byte(`{"version":1,"context":{"script":"a%b","env":{"SHELL":"\u001b"}},"redacted":["T"]}`), "password=hunter2hunter2\n-----END RSA PRIVATE KEY-----")
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, rec []byte, output string) {
		p := filepath.Join(dir, "r.json")
		if err := os.WriteFile(p, rec, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := loadFile(p)
		if err != nil {
			s = Snapshot{Context: Context{Env: map[string]string{}}}
		}
		here := Snapshot{Host: "b", Context: Context{Argv: []string{"y"}, Cwd: "/", Env: map[string]string{"PATH": "/bin", "T": "1"}}}
		var out bytes.Buffer
		pr := printer{&out, false}
		for _, raw := range []bool{true, false} {
			g, _, factors, untested, unchecked := compare(here, s, "b", here.Context.Env, raw)
			pr.list([2]string{"a", "b"}, factors, untested, unchecked)
			for _, status := range []string{"found", "good-fails", "bad-passes", "bad-unusable", "needs-input", "flaky", "limit"} {
				r := Report{Status: status, Causes: factors, Fixed: g, BadPlace: "cron", Failed: g, Failure: Result{Code: 1, Output: hideSecrets(output, g.Env)}}
				if status == "found" && len(factors) == 0 {
					continue
				}
				for _, place := range []string{"busybox-cron", "clean-ci", "github", "ssh", "systemd", "terminal", "cron"} {
					if r.BadPlace = place; status == "found" || place == "cron" {
						pr.report(r, 1, output)
					}
				}
				_ = r.answer(1, output)
			}
		}
		_, _ = crontabLine(output, "vixie")
		for _, c := range out.String() {
			if c != '\n' && (c < ' ' || c == 0x7f || c == 0x202e || (c >= 0x80 && c < 0xa0)) {
				t.Fatalf("control character %U in\n%q", c, out.String())
			}
		}
		if md, _ := summary(1, output, here, &s, false); strings.ContainsRune(md, 0x1b) {
			t.Fatalf("%q", md)
		}
	})
}
