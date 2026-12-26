package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 'clean --help' once deleted every recording.
func TestHelpAndTyposNeverDelete(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.whynot(side{}, "record", "--", "true")
	count := func() int {
		f, _ := filepath.Glob(b.dir + "/store/*.json")
		return len(f)
	}
	for _, c := range []struct {
		arg  string
		code int
	}{{"--help", 0}, {"-h", 0}, {"--typo", 2}, {"extra", 2}} {
		if out, code := b.whynot(side{}, "clean", c.arg); code != c.code || count() != 1 {
			t.Errorf("clean %s: exit %d, %d recordings left\n%s", c.arg, code, count(), out)
		}
	}
	if _, code := b.whynot(side{}, "clean"); code != 0 || count() != 0 {
		t.Errorf("clean: exit %d, %d recordings left", code, count())
	}
}

func TestHelpForEveryCommand(t *testing.T) {
	for _, name := range strings.Fields(commandWords) {
		if commandHelp[name] == "" {
			t.Errorf("%s has no help", name)
		}
	}
	if len(commandHelp) != len(strings.Fields(commandWords)) {
		t.Error("commandHelp and commandWords list different commands")
	}
	b := newBox(t)
	if out, code := b.whynot(side{}, "cron", "--help"); code != 0 || !strings.Contains(out, "whynot cron") {
		t.Errorf("exit %d\n%s", code, out)
	}
	// --help after the command belongs to the command.
	if out, code := b.whynot(side{}, "record", "--", "sh", "-c", `echo "$1"`, "sh", "--help"); code != 0 || !strings.Contains(out, "--help\n") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestJSON(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\n[ -n \"$API_TOKEN\" ] || { echo 'no token' >&2; exit 4; }\n")
	out, code := b.whynot(side{env: []string{"API_TOKEN=hunter2hunter2"}}, "cron", "--yes", "--json", "--", "./job.sh")
	var a jsonAnswer
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if code != 1 || a.Status != "found" || a.ExitCode != 4 || len(a.Causes) != 1 || a.Causes[0].Name != "API_TOKEN" || a.Causes[0].Fails != nil {
		t.Errorf("exit %d\n%s", code, out)
	}
	if strings.Contains(out, "hunter2") {
		t.Error("secret printed")
	}
	b.whynot(side{}, "record", "--", "true")
	out, _ = b.whynot(side{}, "list", "--json")
	var l []jsonRecording
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l) != 1 {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestSavedFileIsPrivate(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("old.json", "{}") // starts out readable by everyone
	if _, code := b.whynot(side{}, "record", "-o", "old.json", "--", "true"); code != 0 {
		t.Fatal(code)
	}
	if st, _ := os.Stat(b.dir + "/old.json"); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}

func TestCompletionsParse(t *testing.T) {
	for _, sh := range []string{"bash", "zsh", "fish"} {
		path, err := exec.LookPath(sh)
		if err != nil {
			t.Logf("%s is not installed, skipped", sh)
			continue
		}
		cmd := exec.Command(path, "-n")
		cmd.Stdin = strings.NewReader(completions[sh])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", sh, err, out)
		}
	}
}
