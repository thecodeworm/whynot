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

func TestHelpForAnUnknownCommand(t *testing.T) {
	b := newBox(t)
	if out, code := b.whynot(side{}, "help", "bogus"); code != 2 || !strings.Contains(out, `unknown command "bogus"`) {
		t.Errorf("exit %d\n%s", code, out)
	}
	if _, code := b.whynot(side{}, "help", "cron", "ssh"); code != 2 {
		t.Errorf("two names: exit %d", code)
	}
	if out, code := b.whynot(side{}, "help", "cron"); code != 0 || !strings.Contains(out, "whynot cron [options]") {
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

func TestFishOffersEveryOption(t *testing.T) {
	for _, w := range []string{
		`from cron ci ssh record" -s c -x -d "`, `from record env" -s o -r -d "`, `from summary" -l setup -r -d "`,
		`from summary" -l exit -x -d "`, `from help" -f -a "` + commandWords + `"`,
	} {
		if !strings.Contains(completions["fish"], w) {
			t.Errorf("missing %s", w)
		}
	}
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish is not installed")
	}
	for line, want := range map[string]string{"whynot record -": "-c", "whynot env -": "-o", "whynot summary --": "--setup", "whynot help ": "explain"} {
		cmd := exec.Command(fish, "--no-config", "-c", completions["fish"]+"\ncomplete -C '"+line+"'")
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains("\n"+string(out), "\n"+want) {
			t.Errorf("%q: %v\n%s", line, err, out)
		}
	}
}

// After -- comes the command, and its options are its own.
func TestBashCompletionStopsAtTheCommand(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	for words, want := range map[string]string{
		"whynot cron --": "--yes", "whynot cron --yes --l": "--list", "whynot cron -- ./job.sh --": "", "whynot record -- -": "",
	} {
		code := completions["bash"] + "\nCOMP_WORDS=(" + words + "); COMP_CWORD=$((${#COMP_WORDS[@]} - 1)); _whynot; echo \"${COMPREPLY[*]}\""
		out, err := exec.Command(bash, "--norc", "-c", code).CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || !strings.HasPrefix(got, want) || (want == "" && got != "") {
			t.Errorf("%q: %v, got %q", words, err, got)
		}
	}
}

func TestZshCompletionStopsAtTheCommand(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("no zsh here")
	}
	for words, want := range map[string]string{
		"whynot cron --":              "--yes",
		"whynot explain --":           "--yes",
		"whynot cron -- ./job --":     "files\n",
		"whynot record -- git add --": "files\n",
	} {
		// These two only exist while zsh completes, so stand-ins print what they get.
		code := "compdef() { :; }; compadd() { echo $*; }; _files() { echo files; }\n" + completions["zsh"] +
			"\nwords=(" + words + "); CURRENT=$#words; _whynot"
		out, err := exec.Command(zsh, "-f", "-c", code).CombinedOutput()
		if err != nil || !strings.Contains(string(out), want) || want == "files\n" && string(out) != want {
			t.Errorf("%q offers %q, want %q (%v)", words, out, want, err)
		}
	}
}

func TestWrongOptionPointsToHelp(t *testing.T) {
	b := newBox(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"cron", "--bogus", "--", "true"}, "whynot: unknown option --bogus. See: whynot help cron"},
		{[]string{"cron", "--timeout", "abc", "--", "true"}, `whynot: invalid value "abc" for option --timeout: parse error. See: whynot help cron`},
		{[]string{"record", "--bogus"}, "whynot: unknown option --bogus. See: whynot help record"},
		{[]string{"cron", "--timeout"}, "whynot: option --timeout needs a value. See: whynot help cron"},
		{[]string{"record", "-o"}, "whynot: option -o needs a value. See: whynot help record"},
		{[]string{"cron", "--json=maybe", "--", "true"}, `whynot: invalid value "maybe" for option --json: parse error. See: whynot help cron`},
		{[]string{"cron", "-x", "--", "true"}, "whynot: unknown option -x. See: whynot help cron"},
	} {
		out, code := b.whynot(side{}, c.args...)
		if code != 2 || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, want %q\n%s", c.args, code, c.want, out)
		}
	}
}
