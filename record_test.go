package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A server that the command starts must not hold up record, and must still be
// able to write errors after whynot has exited.
func TestRecordDoesNotWaitForPrograms(t *testing.T) {
	needsUnix(t, "/bin/sh")
	t.Parallel()
	b := newBox(t)
	log, err := os.Create(b.dir + "/log")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(self, "record", "-o", "r.json", "--", "/bin/sh", "-c",
		"(sleep 6; echo late one >&2; echo late two >&2; touch survived) & echo early >&2; exit 3")
	cmd.Dir, cmd.Stdout, cmd.Stderr = b.dir, log, log
	cmd.Env = []string{"WHYNOT_TEST_MAIN=1", "HOME=" + b.dir, "PATH=/usr/bin:/bin"}
	start := time.Now()
	_ = cmd.Run()
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
	if c := cmd.ProcessState.ExitCode(); c != 3 {
		t.Errorf("exit %d", c)
	}
	if s, err := loadFile(b.dir + "/r.json"); err != nil || !strings.Contains(s.Stderr, "early") {
		t.Errorf("recorded %q, %v", s.Stderr, err)
	}
	for i := 0; i < 150 && !exists(b.dir+"/survived"); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	out, _ := os.ReadFile(b.dir + "/log")
	if !strings.Contains(string(out), "late one\nlate two\n") || !exists(b.dir+"/survived") {
		t.Errorf("the program left running lost its errors:\n%s", out)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestClueFromTheRecordedError(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job", "#!/bin/sh\n[ -f ready ] && exit 0\necho 'job: faketool: command not found' >&2\nexit 127\n")
	b.whynot(side{env: []string{"MODE=ci"}}, "record", "--", "./job")
	b.write("ready", "")
	b.whynot(side{}, "record", "--", "./job")
	out, code := b.whynot(side{}, "explain", "--yes")
	if code != 3 || !strings.Contains(out, "still passes") || !strings.Contains(out, "A clue, not proven: `faketool`") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestClueFromRecordedMacPrivacyError(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	t.Parallel()
	b := newBox(t)
	b.write("Documents/note.txt", "hi\n")
	b.write("job", "#!/bin/sh\n[ -f ready ] && exit 0\necho \"ls: $HOME/Documents: Operation not permitted\" >&2\nexit 1\n")
	b.whynot(side{env: []string{"MODE=cron"}}, "record", "--", "./job")
	b.write("ready", "")
	b.whynot(side{}, "record", "--", "./job")
	out, code := b.whynot(side{}, "explain", "--yes")
	if code != 3 || !strings.Contains(out, "still passes") || !strings.Contains(out, "A clue, not proven:") || !strings.Contains(out, "Full Disk Access") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// Record runs exec.Cmd.Start; replay can run syscall.Exec in the resource-limit
// helper. Both must distinguish an absent interpreter from an unusable path.
func TestBrokenInterpreterExitParity(t *testing.T) {
	needsUnix(t, "programs that a #! line can name")
	t.Parallel()
	for _, test := range []struct {
		name, interpreter string
		want              int
	}{
		{"not-directory", "plain.txt/python3", 126},
		{"symlink-loop", "loop", 126},
		{"missing", "does-not-exist", 127},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := newBox(t)
			b.write("plain.txt", "x")
			if err := os.Symlink("loop", b.dir+"/loop"); err != nil {
				t.Fatal(err)
			}
			b.write("job", "#!"+b.dir+"/"+test.interpreter+"\nexit 0\n")
			out, code := b.whynot(side{}, "record", "-o", "r.json", "--", "./job")
			if code != test.want {
				t.Errorf("record exit %d, want %d: %s", code, test.want, out)
			}
			snap, err := loadFile(b.dir + "/r.json")
			if err != nil {
				t.Fatal(err)
			}
			if snap.ExitCode != test.want {
				t.Errorf("stored exit %d, want %d", snap.ExitCode, test.want)
			}
			out, code = b.whynot(side{}, "ci", "--yes", "--json", "--", "./job")
			var answer jsonAnswer
			if err := json.Unmarshal([]byte(out), &answer); err != nil {
				t.Fatalf("replay JSON: %v: %s", err, out)
			}
			if code != 3 || answer.Status != "good-fails" || answer.ExitCode != test.want {
				t.Errorf("replay process exit %d, JSON exit %d, want 3/%d: %s", code, answer.ExitCode, test.want, out)
			}
		})
	}
}
