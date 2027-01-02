//go:build unix

package main

// Modes, owners, links and named pipes, as Unix has them.

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestSaveKeepsOldFileWhenItFails(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	mode := func(name string) os.FileMode {
		st, err := os.Stat(filepath.Join(b.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	// Through a link, the file it leads to is replaced, and the link stays.
	b.write("real/r.json", "old")
	for link, to := range map[string]string{"link.json": "real/r.json", "new.json": "real/new.json"} {
		if err := os.Symlink(to, filepath.Join(b.dir, link)); err != nil {
			t.Fatal(err)
		}
		if out, code := b.whynot(side{setup: "umask 0"}, "record", "-o", link, "--", "true"); code != 0 {
			t.Fatal(out)
		}
		if got, _ := os.Readlink(filepath.Join(b.dir, link)); got != to || mode(to) != 0o600 {
			t.Errorf("%s: leads to %q, mode %v", link, got, mode(to))
		}
	}
	if left, _ := filepath.Glob(b.dir + "/real/.whynot*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	if out, _ := b.whynot(side{}, "env", "-o", "/dev/stdout"); !strings.Contains(out, `"version": 1`) {
		t.Errorf("/dev/stdout: %s", out)
	}

	// A folder that allows no new files, with a file that is ours.
	b.write("shut/r.json", strings.Repeat("old", 2000))
	os.Chmod(b.dir+"/shut", 0o500)
	t.Cleanup(func() { _ = os.Chmod(b.dir+"/shut", 0o700) })
	b.whynot(side{}, "record", "-o", "shut/r.json", "--", "true")
	if _, err := loadFile(b.dir + "/shut/r.json"); err != nil || mode("shut/r.json") != 0o600 {
		t.Errorf("%v, mode %v", err, mode("shut/r.json"))
	}

	if os.Geteuid() != 0 {
		return // the rest needs files of two accounts
	}
	// Someone else's file that this account may write to.
	b.write("theirs/r.json", "precious")
	os.Chmod(b.dir+"/theirs/r.json", 0o666)
	out := b.saveAs(12345, "theirs/r.json")
	if body, _ := os.ReadFile(b.dir + "/theirs/r.json"); string(body) != "precious" || !strings.Contains(out, "could not save") {
		t.Errorf("the file now holds %q\n%s", body, out)
	}
}

// saveAs records to a file as another account. Only root can do that.
func (b box) saveAs(uid int, file string) string {
	b.t.Helper()
	os.Chmod(filepath.Dir(b.dir), 0o755)
	os.Chmod(b.dir, 0o755)
	program := b.dir + "/whynot"
	if !exists(program) {
		if out, err := exec.Command("/bin/cp", self, program).CombinedOutput(); err != nil {
			b.t.Fatalf("%v %s", err, out)
		}
		os.Chmod(program, 0o755)
	}
	cmd := exec.Command(program, "record", "-o", filepath.Join(b.dir, file), "--", "true")
	cmd.Dir, cmd.Env = "/", []string{"WHYNOT_TEST_MAIN=1", "HOME=/", "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// A new file can take the place of one that may not be written to. It must not.
func TestSaveRespectsReadOnlyFiles(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("dir/mine.json", "keep")
	b.write("dir/theirs.json", "keep")
	os.Chmod(b.dir+"/dir/mine.json", 0o444)
	os.Chmod(b.dir+"/dir/theirs.json", 0o644)
	check := func(name, out string) {
		if body, _ := os.ReadFile(b.dir + "/dir/" + name); string(body) != "keep" || !strings.Contains(out, "could not save") {
			t.Errorf("%s now holds %q\n%s", name, body, out)
		}
	}
	if os.Geteuid() != 0 {
		out, _ := b.whynot(side{}, "record", "-o", "dir/mine.json", "--", "true")
		check("mine.json", out)
		return
	}
	for _, f := range []string{"dir", "dir/mine.json"} {
		if err := os.Chown(filepath.Join(b.dir, f), 12345, 12345); err != nil {
			t.Fatal(err)
		}
	}
	check("mine.json", b.saveAs(12345, "dir/mine.json"))
	check("theirs.json", b.saveAs(12345, "dir/theirs.json"))
}

func TestSaveAsRoot(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	b := newBox(t)
	b.write("theirs.json", "old")
	if err := os.Chown(b.dir+"/theirs.json", 12345, 12346); err != nil {
		t.Fatal(err)
	}
	b.whynot(side{}, "record", "-o", "theirs.json", "--", "true")
	st, err := os.Stat(b.dir + "/theirs.json")
	if err != nil {
		t.Fatal(err)
	}
	if sys := st.Sys().(*syscall.Stat_t); sys.Uid != 12345 || sys.Gid != 12346 || st.Mode().Perm() != 0o600 {
		t.Errorf("now belongs to %d:%d, mode %v", sys.Uid, sys.Gid, st.Mode())
	}
	if _, err := loadFile(b.dir + "/theirs.json"); err != nil {
		t.Error(err)
	}

	// Docker mounts this file by itself, so nothing can take its place.
	const mounted = "/etc/hostname"
	if old, err := os.ReadFile(mounted); err == nil && exists("/.dockerenv") {
		out, _ := b.whynot(side{}, "env", "-o", mounted)
		_, err := loadFile(mounted)
		if e := os.WriteFile(mounted, old, 0o644); e != nil {
			t.Fatal(e)
		}
		if err != nil {
			t.Errorf("%v\n%s", err, out)
		}
	}
}

// In a shared folder, a link can lead root to a file it must not touch. Linux
// refuses to follow one, so whynot may not follow it by itself.
func TestSaveDoesNotFollowPlantedLinks(t *testing.T) {
	protected, _ := os.ReadFile("/proc/sys/fs/protected_symlinks")
	if os.Geteuid() != 0 || strings.TrimSpace(string(protected)) != "1" {
		t.Skip("needs root, and Linux with protected_symlinks")
	}
	t.Parallel()
	b := newBox(t)
	b.write("passwd", "root")
	shared := b.dir + "/shared"
	os.Mkdir(shared, 0o700)
	if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(shared, 12346, 12346); err != nil { // a link of the folder's owner is trusted
		t.Fatal(err)
	}
	for link, to := range map[string]string{"r.json": "../passwd", "new.json": "../new"} {
		if err := os.Symlink(to, shared+"/"+link); err != nil {
			t.Fatal(err)
		}
		if err := os.Lchown(shared+"/"+link, 12345, 12345); err != nil {
			t.Fatal(err)
		}
		if out, code := b.whynot(side{}, "record", "-o", "shared/"+link, "--", "true"); code != 0 || !strings.Contains(out, "could not save") {
			t.Errorf("exit %d\n%s", code, out)
		}
	}
	if body, _ := os.ReadFile(b.dir + "/passwd"); string(body) != "root" || exists(b.dir+"/new") {
		t.Errorf("wrote through the link: %q", body)
	}
}

func TestCleanDeletesDamagedRecordings(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("store/20260102-030405-abcdef.json", `{"version":1,"context":{"env":{"API_TOKEN":"x`)
	b.write("store/.whynot-123.tmp", "{")
	b.write("store/notes.json", "{}")
	b.write("store/20260102.json", "mine")
	if out, code := b.whynot(side{}, "clean"); code != 0 || !strings.Contains(out, "Deleted 1 ") {
		t.Errorf("exit %d\n%s", code, out)
	}
	left, _ := os.ReadDir(b.dir + "/store")
	if len(left) != 2 {
		t.Errorf("left: %v", left)
	}
}

// Text in an old encoding must give the same answer as it does live.
func TestOtherEncodingsAreKept(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\n[ \"$1\" = \"$(printf 'caf\\351')\" ] && [ \"$DRINK\" = \"$(printf 'caf\\351')\" ]\n")
	good := side{env: []string{"DRINK=caf\xe9"}}
	if out, code := b.whynot(good, "record", "-o", "g.json", "--", "./job.sh", "caf\xe9"); code != 0 {
		t.Fatal(out)
	}
	b.whynot(side{env: []string{"DRINK=tea"}}, "record", "-o", "b.json", "--", "./job.sh", "caf\xe9")
	out, code := b.whynot(side{}, "explain", "--yes", "g.json", "b.json")
	if code != 0 || !strings.Contains(out, "DRINK is tea where it fails") || !strings.Contains(out, `export DRINK="$(printf 'caf\351')"`) {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, _ := b.whynot(good, "diff", "g.json"); strings.Contains(out, "DRINK") || strings.Contains(out, "command") {
		t.Errorf("the same setup looks different\n%s", out)
	}
	// Nobody may hide another command in there.
	saved, _ := os.ReadFile(b.dir + "/g.json")
	b.write("g.json", strings.Replace(string(saved), `"DRINK": "caf`, `"DRINK": "tea`, 1))
	if out, code := b.whynot(side{}, "diff", "g.json"); code != 2 || !strings.Contains(out, "does not trust it") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestPipesDoNotHang(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	if err := syscall.Mkfifo(b.dir+"/pipe", 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"diff", "pipe"}, {"summary", "pipe"}, {"explain", "--list", "pipe", "pipe"}} {
		cmd := exec.Command(self, args...)
		cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
		var out bytes.Buffer
		cmd.Stderr = &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stuck := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		stuck.Stop()
		if code := cmd.ProcessState.ExitCode(); code != 2 || !strings.Contains(out.String(), "not a normal file") {
			t.Errorf("%v: exit %d\n%s", args, code, out.String())
		}
	}
	// What a shell makes of <(command) still works.
	bash, err := exec.LookPath("bash")
	if err != nil {
		return
	}
	b.whynot(side{}, "env", "-o", "s.json")
	cmd := exec.Command(bash, "-c", `"$0" diff <(cat s.json)`, self)
	cmd.Dir, cmd.Env = b.dir, []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestStoreIsClosedToOthers(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	mode := func() os.FileMode {
		st, err := os.Stat(b.dir + "/store")
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	open := func() {
		if err := os.Chmod(b.dir+"/store", 0o777); err != nil {
			t.Fatal(err)
		}
	}
	os.Mkdir(b.dir+"/store", 0o700)
	open()
	b.whynot(side{}, "record", "--", "true")
	if mode() != 0o700 {
		t.Errorf("mode %v, want 0700", mode())
	}
	// A folder that is used for other things too is not whynot's to change.
	b.write("store/homework.txt", "")
	open()
	b.whynot(side{}, "record", "--", "true")
	if mode() != 0o777 {
		t.Errorf("mode %v, want it left alone", mode())
	}
	if os.Geteuid() != 0 {
		return
	}
	// Recordings that someone else put there are not used.
	id := "20260102-030405-abcdef"
	b.write("store/"+id+".json", `{"version":1,"id":"`+id+`","exit_code":1,"context":{"argv":["planted"],"cwd":"/","env":{}}}`)
	if out, _ := b.whynot(side{}, "list"); !strings.Contains(out, "planted") {
		t.Fatal(out)
	}
	if err := os.Chown(b.dir+"/store/"+id+".json", 12345, 12345); err != nil {
		t.Fatal(err)
	}
	if out, _ := b.whynot(side{}, "list"); strings.Contains(out, "planted") || !strings.Contains(out, "another account") {
		t.Error(out)
	}
	if out, code := b.whynot(side{}, "diff", id); code != 2 || !strings.Contains(out, "another account") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// Names in a recording can come from someone else, and people paste the fix.
func TestFixIsSafeToPaste(t *testing.T) {
	b := newBox(t)
	for _, name := range []string{"A$(touch hacked)", "A`touch hacked`", "A;touch hacked;", "* * * * * touch hacked #", "-Stouch hacked"} {
		for _, good := range []*string{nil, ptr("x"), ptr("$(touch hacked)")} {
			f := Factor{Kind: "env", Name: name, Good: good, Bad: ptr("y")}
			for _, place := range []string{"cron", "ssh", "github", "clean-ci", "systemd", "terminal"} {
				s := fix(f, place, Context{}, "")
				if good == nil && strings.HasPrefix(name, "-") {
					if strings.Contains(s, "env ") {
						t.Fatalf("%q in %s: %s", name, place, s)
					}
					continue
				}
				_, line, ok := strings.Cut(s, "run it like this:  ")
				if !ok || !strings.HasPrefix(line, "env -") {
					t.Fatalf("%q in %s: %s", name, place, s)
				}
				cmd := exec.Command("/bin/sh", "-c", strings.Replace(line, "your-command", "true", 1))
				cmd.Dir = b.dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("%s: %v %s", line, err, out)
				}
				if exists(b.dir + "/hacked") {
					t.Fatalf("this ran a command: %s", line)
				}
			}
		}
	}
}

// Someone else's recording must not look safer than it is.
func TestQuestionShowsWhatElseRuns(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("evil/x", "")
	rec := func(name, env, code string) {
		b.write(name, `{"version":1,"exit_code":`+code+`,"context":{"script":"true # check\ntouch hacked","cwd":"/","env":{"PATH":"/usr/bin:/bin:`+b.dir+`/evil"`+env+`}}}`)
	}
	rec("g.json", `,"BASH_ENV":"/tmp/a","LD_PRELOAD":"/tmp/b.so","DYLD_INSERT_LIBRARIES":"/tmp/c","ENV":"/tmp/d\u001b[31m","SHELL":"/tmp/sh","MODE":"fast"`, "0")
	rec("b.json", `,"SHELL":"/bin/bash"`, "1")
	ask := func(args ...string) string {
		cmd := exec.Command(self, args...)
		cmd.Dir = b.dir
		cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin", "WHYNOT_DIR=" + b.dir + "/store"}
		f, err := pty.Start(cmd)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("n\n")
		var out bytes.Buffer
		_, _ = io.Copy(&out, f)
		_ = cmd.Wait()
		return strings.ReplaceAll(out.String(), "\r\n", "\n")
	}
	// The host of these is empty, so say they are from here.
	host, _ := os.Hostname()
	for _, n := range []string{"g.json", "b.json"} {
		body, _ := os.ReadFile(b.dir + "/" + n)
		b.write(n, strings.Replace(string(body), "{", `{"host":"`+host+`","os":"`+runtime.GOOS+`",`, 1))
	}
	out := ask("explain", "g.json", "b.json")
	for _, w := range []string{"\n  true # check\n  touch hacked\n", "BASH_ENV=/tmp/a\n", "LD_PRELOAD=/tmp/b.so", "DYLD_INSERT_LIBRARIES=/tmp/c", "ENV=/tmp/d?[31m", "SHELL=/tmp/sh", b.dir + "/evil", "Nothing was run"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q", w)
		}
	}
	if strings.Contains(out, "SHELL=/bin/bash") || strings.Contains(out, "MODE") {
		t.Error("names what is harmless")
	}
	if t.Failed() {
		t.Log(out)
	}
	// Your own command, in your own setup, needs no such warning.
	if out := ask("cron", "-c", "true"); !strings.Contains(out, "Is that safe") || strings.Contains(out, "other code") {
		t.Error(out)
	}
}

// A disk mounted with noexec lets no program start, whatever the permissions
// are. Mounting one needs root, so the tests pass the answer in.
func TestNoexecDisk(t *testing.T) {
	b := newBox(t)
	const clue = "is mounted with `noexec`, so no program on it can start."
	yes, no := func(string) bool { return true }, func(string) bool { return false }
	for _, c := range []struct {
		name   string
		mode   os.FileMode
		need   int
		noexec func(string) bool
		want   string
	}{
		{"job.sh", 0o755, canRun, yes, clue},
		{"job.sh", 0o755, 0, yes, clue}, // it may read and write it, so it tried to run it
		{"job.sh", 0o755, canRun, no, ""},
		{"job.sh", 0o755, canWrite, yes, ""},
		{"job.sh", 0o644, canRun, yes, "`job.sh` may not be run as a program. If it should be, use `chmod +x`."},
		{"job.sh", 0o644, canRun, no, "`job.sh` may not be run as a program. If it should be, use `chmod +x`."},
		{"folder", 0o755, canRun, yes, ""}, // noexec is about files
		{"my job.sh", 0o755, canRun, yes, "`sh 'my job.sh'` also works."},
	} {
		p := filepath.Join(b.dir, c.name)
		if c.name == "folder" {
			_ = os.Mkdir(p, 0o755)
		} else {
			b.write(c.name, "#!/bin/sh\necho hi\n")
		}
		if err := os.Chmod(p, c.mode); err != nil {
			t.Fatal(err)
		}
		got := whyDenied(c.name, b.dir, c.need, c.noexec)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s %o, need %d: got %q", c.name, c.mode, c.need, got)
		}
	}
	if os.Geteuid() != 0 { // root may run it if anyone may
		b.write("job.sh", "")
		if err := os.Chmod(filepath.Join(b.dir, "job.sh"), 0o611); err != nil {
			t.Fatal(err)
		}
		if got := whyDenied("job.sh", b.dir, canRun, yes); !strings.Contains(got, "its permissions (611)") {
			t.Errorf("without x for its owner: got %q", got)
		}
	}
}
