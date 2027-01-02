package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
func TestUnknownCommandSuggestions(t *testing.T) {
	b := newBox(t)

	tests := []struct {
		input string
		want  string
	}{
		{"recrod", "record"},
		{"crn", "cron"},
		{"explian", "explain"},
	}

	for _, tt := range tests {
		out, code := b.whynot(side{}, tt.input)

		if code != 2 {
			t.Errorf("%s: expected exit code 2, got %d", tt.input, code)
		}

		if !strings.Contains(out, "Did you mean '"+tt.want+"'?") {
			t.Errorf("%s: expected suggestion %q\n%s", tt.input, tt.want, out)
		}
	}
}

func TestUnknownCommandWithoutSuggestion(t *testing.T) {
	b := newBox(t)

	for _, input := range []string{
		"./backup.sh",
		"ls",
		"git",
		"test",
		"bash",
		"",
	} {
		out, code := b.whynot(side{}, input)

		if code != 2 {
			t.Errorf("%q: expected exit code 2, got %d", input, code)
		}

		if strings.Contains(out, "Did you mean") {
			t.Errorf("%q: unexpected suggestion:\n%s", input, out)
		}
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
	if a.Clue != "" || a.OddCharacters == nil || len(a.OddCharacters) != 0 {
		t.Errorf("expected no hints: %s", out)
	}

	b.write("missing.sh", "#!/bin/sh\necho –l > logs/out.txt\n")
	out, code = b.whynot(side{}, "cron", "--yes", "--json", "--", "./missing.sh")
	var missing jsonAnswer
	if err := json.Unmarshal([]byte(out), &missing); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if code != 3 || !strings.Contains(missing.Clue, "no folder `logs`") || len(missing.Causes) != 0 {
		t.Errorf("expected an unproven clue: %s", out)
	}
	if odd := missing.OddCharacters; len(odd) != 1 || !strings.Contains(odd[0], "line 2 has a long dash") {
		t.Errorf("expected a long dash warning: %s", out)
	}

	b.whynot(side{}, "record", "--", "true")
	out, _ = b.whynot(side{}, "list", "--json")
	var l []jsonRecording
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l) != 1 {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestCronListJSON(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\ntouch ran\n")

	out, code := b.whynot(
		side{env: []string{"API_TOKEN=hunter2hunter2", "REGION=eu"}},
		"cron", "--list", "--json", "--", "./job.sh",
	)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}

	var got jsonDifferences
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}

	var region, token *jsonDifference
	for i := range got.Differences {
		switch got.Differences[i].Name {
		case "REGION":
			region = &got.Differences[i]
		case "API_TOKEN":
			token = &got.Differences[i]
		}
	}

	if region == nil || region.Works == nil || *region.Works != "eu" || region.Fails != nil {
		t.Errorf("REGION difference is wrong\n%s", out)
	}
	if token == nil || token.Works == nil || *token.Works != "(hidden)" {
		t.Errorf("API_TOKEN was not hidden\n%s", out)
	}
	if strings.Contains(out, "hunter2") {
		t.Error("secret printed")
	}
	if got.Untested == nil || len(got.Untested) != 0 {
		t.Errorf("untested should be an empty JSON array, got %v", got.Untested)
	}
	if got.Hidden == nil || len(got.Hidden) != 0 {
		t.Errorf("hidden should be an empty JSON array, got %v", got.Hidden)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "ran")); err == nil {
		t.Error("--list ran the job")
	} else if !os.IsNotExist(err) {
		t.Fatalf("checking whether job ran: %v", err)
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

func TestCompletionCommand(t *testing.T) {
	b := newBox(t)
	for _, shell := range []string{"bash", "zsh", "fish"} {
		out, code := b.whynot(side{}, "completion", shell)
		if code != 0 || out != completions[shell]+"\n" {
			t.Errorf("completion %s: exit %d, output does not match the generated script", shell, code)
		}
	}
	for _, args := range [][]string{{}, {"tcsh"}, {"bash", "zsh"}} {
		out, code := b.whynot(side{}, append([]string{"completion"}, args...)...)
		if code != 2 || !strings.Contains(out, "bash|zsh|fish") {
			t.Errorf("completion %v: exit %d, output %q", args, code, out)
		}
	}
}

func TestCompletionsParse(t *testing.T) {
	needsUnix(t, "the shells these are for")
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
		`from cron ci ssh sudo systemd record" -s c -x -d "`, `from record env" -s o -r -d "`, `from summary" -l setup -r -d "`,
		`from summary" -l exit -x -d "`, `from cron ci ssh sudo systemd explain diff list" -l json -d "`, `from help" -f -a "` + commandWords + `"`,
	} {
		if !strings.Contains(completions["fish"], w) {
			t.Errorf("missing %s", w)
		}
	}
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish is not installed")
	}
	for line, want := range map[string]string{"whynot record -": "-c", "whynot env -": "-o", "whynot summary --": "--setup", "whynot help ": "explain", "whynot diff --": "--json"} {
		cmd := exec.Command(fish, "--no-config", "-c", completions["fish"]+"\ncomplete -C '"+line+"'")
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains("\n"+string(out), "\n"+want) {
			t.Errorf("%q: %v\n%s", line, err, out)
		}
	}
}

// After -- comes the command, and its options are its own.
func TestBashCompletionStopsAtTheCommand(t *testing.T) {
	needsUnix(t, "bash")
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	for words, want := range map[string]string{
		"whynot cron --": "--yes", "whynot cron --yes --l": "--list", "whynot diff --j": "--json", "whynot cron -- ./job.sh --": "", "whynot record -- -": "",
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
		"whynot diff --":              "--json",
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
		{[]string{"cron", "--timeout", "abc", "--", "true"},
			`whynot: invalid value "abc" for option --timeout: needs a unit, such as 30s or 2m. See: whynot help cron`},
		{[]string{"cron", "--timeout", "30", "--", "true"},
			`whynot: invalid value "30" for option --timeout: needs a unit, such as 30s or 2m. See: whynot help cron`},
		{[]string{"cron", "--max-runs", "abc", "--", "true"},
			`whynot: invalid value "abc" for option --max-runs: parse error. See: whynot help cron`},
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

func TestTimeoutAcceptsUnit(t *testing.T) {
	fs := newFlags("cron")
	var x explainFlags
	x.add(fs)

	if err := fs.Parse([]string{"--timeout", "30s"}); err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if x.timeout != 30*time.Second {
		t.Fatalf("timeout = %v, want 30s", x.timeout)
	}
}

func TestExplainMissingRecording(t *testing.T) {
	t.Parallel()
	long := "false # " + strings.Repeat("a", 100)
	unsafe := "false # \x1b[31m\n# second line"
	for _, c := range []struct {
		name       string
		recordings [][]string
		want       []string
		notWant    []string
	}{
		{
			name: "empty",
			want: []string{"whynot: no recordings yet. Start with: whynot record -- ./your-command\n"},
		},
		{
			name:       "only failures",
			recordings: [][]string{{"--", "false"}, {"--", "false"}},
			want:       []string{`"false" failed 2 times, but there is no recording where it passed`, "Run this where it works: whynot record -- false"},
		},
		{
			name:       "only passes",
			recordings: [][]string{{"--", "true"}, {"--", "true"}},
			want:       []string{`"true" passed 2 times, but there is no recording where it failed`, "Run this where it fails: whynot record -- true"},
		},
		{
			name:       "different commands",
			recordings: [][]string{{"--", "false", "old-fail"}, {"--", "true", "old-pass"}, {"--", "false", "new-fail"}, {"--", "true", "new-pass"}},
			want:       []string{"need one passing and one failing recording of the same command", `latest pass: "true new-pass"`, `latest fail: "false new-fail"`},
			notWant:    []string{"old-pass", "old-fail", "whynot record"},
		},
		{
			name:       "count matching failures only",
			recordings: [][]string{{"--", "false"}, {"--", "false", "different"}},
			want:       []string{`"false different" failed 1 time,`},
		},
		{
			name:       "script",
			recordings: [][]string{{"-c", "echo hi; false"}},
			want:       []string{`"echo hi; false" failed 1 time`, "whynot record -c 'echo hi; false'"},
		},
		{
			name:       "shortened command",
			recordings: [][]string{{"-c", long}},
			want:       []string{long[:80] + "...", "Record the same command where it works", "whynot list"},
			notWant:    []string{"whynot record", long},
		},
		{
			name:       "cleaned command",
			recordings: [][]string{{"-c", unsafe}},
			want:       []string{"false # ", "second line", "Record the same command where it works", "whynot list"},
			notWant:    []string{"\x1b", "whynot record"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBox(t)
			for _, args := range c.recordings {
				if out, code := b.whynot(side{}, append([]string{"record"}, args...)...); !strings.Contains(out, "recorded in") || (code != 0 && code != 1) {
					t.Fatalf("record %q: exit %d\n%s", args, code, out)
				}
			}
			out, code := b.whynot(side{}, "explain")
			if code != 2 {
				t.Errorf("exit %d, want 2\n%s", code, out)
			}
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in %q", want, out)
				}
			}
			for _, notWant := range c.notWant {
				if strings.Contains(out, notWant) {
					t.Errorf("unexpected %q in %q", notWant, out)
				}
			}
		})
	}
}

func TestShowRecording(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.whynot(side{env: []string{"API_TOKEN=hunter2", "VISIBLE=ok"}}, "record", "--", "sh", "-c", `echo x >> count; echo "$API_TOKEN" >&2; echo final >&2; exit 7`)
	list, _ := b.whynot(side{}, "list")
	if len(strings.Fields(list)) == 0 {
		t.Fatal("missing recording")
	}
	id := strings.Fields(list)[0]
	out, code := b.whynot(side{}, "show", id)
	for _, want := range []string{"Command:", "Exit code: 7", "final", "VISIBLE=ok", "API_TOKEN=(hidden)"} {
		if code != 0 || !strings.Contains(out, want) || strings.Contains(out, "hunter2") {
			t.Fatalf("want %q in exit %d: %s", want, code, out)
		}
	}
	data, err := os.ReadFile(filepath.Join(b.dir, "count"))
	if err != nil || string(data) != "x\n" {
		t.Fatalf("command should only run once: %q %v", data, err)
	}
	for _, args := range [][]string{{"show"}, {"show", id, id}, {"show", "missing"}, {"show", "--json", id}} {
		if out, code := b.whynot(side{}, args...); code != 2 || strings.Contains(out, "VISIBLE=ok") {
			t.Errorf("%v exit %d: %s", args, code, out)
		}
	}
}

func TestShowSetupFile(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	if out, code := b.whynot(side{env: []string{"VISIBLE=yes", "API_TOKEN=hunter2"}}, "env", "-o", "setup.json"); code != 0 {
		t.Fatalf("env: %s", out)
	}
	out, code := b.whynot(side{}, "show", "setup.json")
	if code != 0 || !strings.Contains(out, "Setup only") || !strings.Contains(out, "VISIBLE=yes") || strings.Contains(out, "hunter2") || strings.Contains(out, "Exit code:") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestShowCleansImportedRecording(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	const esc = "\x1b[2J"
	s := Snapshot{Version: 1, Host: esc + "machine", Place: esc + "cron", Stderr: esc + "last problem", Context: Context{Argv: []string{"faketool", esc + "argument"}, Cwd: esc + "here", Env: map[string]string{"API_TOKEN": "hunter2", "VISIBLE": esc + "printed"}}}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	b.write("import.json", string(data))
	out, code := b.whynot(side{}, "show", "import.json")
	if code != 0 || strings.ContainsAny(out, "\x1b\r") || strings.Contains(out, "hunter2") || !strings.Contains(out, "API_TOKEN=(hidden)") || !strings.Contains(out, "last problem") {
		t.Fatalf("exit %d: %q", code, out)
	}
}
