package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const noteJob = "#!/bin/sh\n[ \"$(printf '%s\\n' \"$NOTE\" | wc -l)\" -eq 2 ]\n"

// Each case is a common "works in my terminal" failure, checked in the place
// where it usually shows up.
func TestPlaces(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		side  side
		args  []string
		code  int
		want  []string
	}{
		{"cron: nvm folder from .bashrc is not in PATH, exit 127",
			map[string]string{
				".nvm/versions/node/v24.1.0/bin/faketool": "#!/bin/sh\necho hi\n",
				".bashrc": "# nvm\nexport NVM_DIR=\"$HOME/.nvm\"\n. \"$NVM_DIR/nvm.sh\"\n",
				"job.sh":  "#!/bin/sh\nfaketool\n"},
			side{env: []string{"SHELL=/bin/bash", "PATH=/usr/bin:/bin:@/.nvm/versions/node/v24.1.0/bin"}},
			[]string{"cron", "--yes", "--", "./job.sh"}, 1,
			[]string{"so `faketool` is not found", "(exit 127)", "PATH comes from ~/.bashrc line 2", "one version from nvm", "bin:@/.nvm"}},
		{"cron: script reads a file next to it",
			map[string]string{"proj/job.sh": "#!/bin/sh\ncat config.txt\n", "proj/config.txt": "x"},
			side{cwd: "proj"},
			[]string{"cron", "--yes", "--", "@/proj/job.sh"}, 1,
			[]string{"it runs in @ instead of @/proj", "cd @/proj && ...", `cd "$(dirname "$0")"`}},
		{"cron: script reads a file next to it, and has a short name",
			map[string]string{"proj/job.sh": "#!/bin/sh\ncat config.txt\n", "proj/config.txt": "x"},
			side{cwd: "proj"},
			[]string{"cron", "--yes", "--", "./job.sh"}, 1,
			[]string{"cd @/proj && ...", `or run it as @/proj/job.sh, with this at the top of a shell script:  cd "$(dirname "$0")"`}},
		{"cron: no home folder, so it was not really tested",
			nil, side{env: []string{"HOME=/no/such/home"}},
			[]string{"cron", "--yes", "--", "true"}, 3,
			[]string{"No clear answer", "could not be recreated", "Differences whynot cannot test here", "/no/such/home (not both"}},
		{"ci -c: the shell of a step",
			nil, side{env: []string{"SHELL=/bin/sh"}},
			[]string{"ci", "--yes", "-c", `[ "${0##*/}" = sh ]`}, 1,
			[]string{"set the shell of the step", "shell: sh"}},
		{"ci: a value with a line break",
			map[string]string{"job.sh": noteJob}, side{env: []string{"NOTE=one\ntwo"}},
			[]string{"ci", "--yes", "--", "./job.sh"}, 1,
			[]string{`NOTE: "one\ntwo"`}},
		{"ssh: a value with a line break",
			map[string]string{"job.sh": noteJob}, side{env: []string{"NOTE=one\ntwo"}},
			[]string{"ssh", "--yes", "--", "./job.sh"}, 1,
			[]string{`export NOTE="$(printf 'one\ntwo')"`}},
		{"cron: a value with a line break",
			map[string]string{"job.sh": noteJob}, side{env: []string{"NOTE=one\ntwo"}},
			[]string{"cron", "--yes", "--", "./job.sh"}, 1,
			[]string{"in a crontab|a crontab cannot hold this value", "so set it near the top of the script", `export NOTE="$(printf 'one\ntwo')"`}},
		{"cron: bash syntax in a script with no #! line",
			map[string]string{"job.sh": "cat <(echo hi)\n"},
			side{env: []string{"SHELL=/bin/bash"}},
			[]string{"cron", "--yes", "--", "./job.sh"}, 1,
			[]string{"no #! line, so it runs with /bin/sh where it fails, but /bin/bash", "first line of @/job.sh", "#!/bin/bash"}},
		{"ci: time zone is UTC",
			map[string]string{"job.sh": "#!/bin/sh\nd=$(date -d @1767225600 +%Y 2>/dev/null || date -r 1767225600 +%Y)\n[ \"$d\" = 2025 ] || { echo \"wrong year $d\" >&2; exit 3; }\n"},
			side{env: []string{"TZ=EST5"}},
			[]string{"ci", "--yes", "--", "./job.sh"}, 1,
			[]string{"TZ is UTC where it fails, but EST5 where it works", "step's env"}},
		{"ci: starts at the top of the checkout",
			map[string]string{"repo/.git/HEAD": "", "repo/web/job.sh": "#!/bin/sh\ncat package.json\n", "repo/web/package.json": "{}"},
			side{cwd: "repo/web"},
			[]string{"ci", "--yes", "--", "@/repo/web/job.sh"}, 1,
			[]string{"it runs in @/repo instead of @/repo/web", `working-directory: "web"`}},
		{"ci: a tool that is only on this machine",
			map[string]string{"tools/faketool": "#!/bin/sh\necho hi\n", "job.sh": "#!/bin/sh\nfaketool\n"},
			side{env: []string{"PATH=@/tools:/usr/bin:/bin"}},
			[]string{"ci", "--yes", "--", "./job.sh"}, 1,
			[]string{"install `faketool` in an earlier step"}},
		{"ssh: variable exported in .bashrc",
			map[string]string{".bashrc": "case $- in *i*) ;; *) return;; esac\nexport REPORT_REGION=eu-west-1\n", "job.sh": "#!/bin/sh\nset -u\necho \"$REPORT_REGION\"\n"},
			side{env: []string{"SHELL=/bin/bash", "REPORT_REGION=eu-west-1"}},
			[]string{"ssh", "--yes", "--", "./job.sh"}, 1,
			[]string{"REPORT_REGION is not set where it fails", "comes from ~/.bashrc line 2. A command over ssh does not get that far", "export REPORT_REGION=eu-west-1"}},
		{"a yes/no question that nobody can answer",
			map[string]string{"job.sh": "#!/bin/sh\nprintf 'Delete old backups? [y/N] '\nread -r a\n[ \"$a\" = y ]\n"},
			side{tty: true},
			[]string{"cron", "--yes", "--timeout", "4s", "--", "./job.sh"}, 3,
			[]string{"stops to ask a question", "Delete old backups? [y/N]", "--yes, -y", "--input y"}},
		{"a yes/no question, with the answer given",
			map[string]string{"job.sh": "#!/bin/sh\nprintf 'Delete old backups? [y/N] '\nread -r a\n[ \"$a\" = y ]\n"},
			side{tty: true},
			[]string{"cron", "--yes", "--timeout", "5s", "--input", "y", "--", "./job.sh"}, 1,
			[]string{"there is no terminal where it fails", "tell the command not to ask"}},
		{"output that changes when it is not a terminal",
			map[string]string{"job.sh": "#!/bin/sh\n[ -t 1 ] || { echo 'not a terminal' >&2; exit 1; }\n"},
			side{tty: true},
			[]string{"ci", "--yes", "--", "./job.sh"}, 1,
			[]string{"there is no terminal where it fails"}},
		{"cron: Python ASCII locale error",
			map[string]string{"job.sh": "#!/bin/sh\necho \"UnicodeEncodeError: 'ascii' codec can't encode character '\\u2713' in position 0: ordinal not in range(128)\" >&2\nexit 1\n"},
			side{},
			[]string{"cron", "--yes", "--", "./job.sh"}, 3,
			[]string{"A clue, not proven:", "LANG=C.UTF-8", "LANG=en_US.UTF-8"}},
		{"cron: setlocale warning",
			map[string]string{"job.sh": "#!/bin/sh\necho 'bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)' >&2\nexit 1\n"},
			side{},
			[]string{"cron", "--yes", "--", "./job.sh"}, 3,
			[]string{"A clue, not proven:", "LC_ALL=C.UTF-8", "unset LC_ALL", "LC_ALL=en_US.UTF-8"}},
		{"nothing wrong", nil, side{}, []string{"ci", "--yes", "--", "true"}, 0, []string{"It works there too"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(c.files["job.sh"], "<(") {
				needsPlainSh(t)
				needsBinBash(t)
			}
			b := newBox(t)
			for n, body := range c.files {
				b.write(n, body)
			}
			args := make([]string, len(c.args))
			for i, a := range c.args {
				args[i] = strings.ReplaceAll(a, "@/", b.dir+"/")
			}
			out, code := b.whynot(c.side, args...)
			if code != c.code {
				t.Errorf("exit %d, want %d", code, c.code)
			}
			for _, w := range c.want {
				found := false
				for _, or := range strings.Split(strings.ReplaceAll(w, "@", b.dir), "|") {
					found = found || strings.Contains(out, or)
				}
				if !found {
					t.Errorf("missing %q", w)
				}
			}
			t.Log("\n" + out)
		})
	}
}

// Checked without running anything, because CI machines often have Node already.
func TestSuggestsSetupAction(t *testing.T) {
	needsUnix(t, "whynot ci")
	f := Factor{Kind: "env", Name: "PATH", Good: ptr("/x/bin"), Add: []string{"/x/bin"}}
	if got := fix(f, "clean-ci", Context{}, "node"); !strings.Contains(got, "actions/setup-node") {
		t.Error(got)
	}
}

// Laptops and servers have different clocks without either one setting TZ.
func TestTimeZoneWithoutTZ(t *testing.T) {
	at := func(zone string) Snapshot {
		return Snapshot{Host: "a", OS: "x", Context: Context{Argv: []string{"x"}, Cwd: "/", Env: map[string]string{}, Zone: zone}}
	}
	g, b, factors, _, _ := compare(at("America/Chicago"), at("UTC"), "a", nil, false)
	if len(factors) != 1 || factors[0].Name != "TZ" || g.Env["TZ"] != "America/Chicago" || b.Env["TZ"] != "UTC" {
		t.Errorf("%+v", factors)
	}
	if _, _, factors, _, _ := compare(at("UTC"), at("UTC"), "a", nil, false); len(factors) != 0 {
		t.Errorf("same zone reported as different: %+v", factors)
	}
	if plainZone("Etc/UTC") != "UTC" {
		t.Error("Etc/UTC should count as UTC")
	}
}

func TestEnvAndDiff(t *testing.T) {
	needsUnix(t, "a PATH with colons")
	t.Parallel()
	b := newBox(t)
	b.write("sub/x", "")
	ci := side{env: []string{"CI=true", "API_TOKEN=hunter2hunter2", "PATH=/usr/bin:/bin:/ci/only"}, cwd: "sub"}
	out, code := b.whynot(ci, "env")
	if code != 0 || !strings.Contains(out, "CI=true") || !strings.Contains(out, "API_TOKEN=(hidden)") || !strings.Contains(out, b.dir+"/sub") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if _, code := b.whynot(ci, "env", "-o", b.dir+"/ci.json"); code != 0 {
		t.Fatal(code)
	}
	saved, _ := os.ReadFile(b.dir + "/ci.json")
	if strings.Contains(string(saved)+out, "hunter2") {
		t.Error("secret leaked")
	}
	out, code = b.whynot(side{env: []string{"PATH=/usr/bin:/bin:/here/only"}}, "diff", "ci.json")
	for _, w := range []string{"only in this shell: /here/only", "only in ci.json: /ci/only", "API_TOKEN", "set (hidden)", "folder"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q", w)
		}
	}
	t.Logf("exit %d\n%s", code, out)

	// Diff does not know which setup works. Its JSON keeps the text output's
	// first/second order and never exposes the secret in the saved setup.
	readDiff := func(s side, args ...string) map[string]json.RawMessage {
		t.Helper()
		out, code := b.whynot(s, append([]string{"diff", "--json"}, args...)...)
		if strings.Contains(out, "hunter2") {
			t.Fatal("secret leaked in JSON")
		}
		var d map[string]json.RawMessage
		if code != 0 || json.Unmarshal([]byte(out), &d) != nil {
			t.Fatalf("diff --json: exit %d\n%s", code, out)
		}
		return d
	}
	checkValues := func(d map[string]json.RawMessage, name, first, second string) {
		t.Helper()
		var rows []map[string]json.RawMessage
		if err := json.Unmarshal(d["differences"], &rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if string(row["name"]) != `"`+name+`"` {
				continue
			}
			if string(row["kind"]) != `"env"` || string(row["first"]) != first || string(row["second"]) != second || row["works"] != nil || row["fails"] != nil {
				t.Errorf("unexpected JSON difference: %v", row)
			}
			return
		}
		t.Errorf("missing difference %s", name)
	}
	here := side{env: []string{"PATH=/usr/bin:/bin:/here/only"}}
	d := readDiff(here, "ci.json")
	checkValues(d, "PATH", `"/usr/bin:/bin:/here/only"`, `"/usr/bin:/bin:/ci/only"`)
	checkValues(d, "API_TOKEN", `null`, `"(hidden)"`)
	if _, code := b.whynot(here, "env", "-o", "here.json"); code != 0 {
		t.Fatal(code)
	}
	d = readDiff(side{}, "ci.json", "here.json")
	checkValues(d, "PATH", `"/usr/bin:/bin:/ci/only"`, `"/usr/bin:/bin:/here/only"`)
	checkValues(d, "API_TOKEN", `"(hidden)"`, `null`)
	d = readDiff(side{}, "ci.json", "ci.json")
	var hidden []string
	if err := json.Unmarshal(d["hidden"], &hidden); err != nil || string(d["differences"]) != "[]" || len(hidden) != 1 || hidden[0] != "API_TOKEN" {
		t.Errorf("same hidden setup: differences=%s, hidden=%s", d["differences"], d["hidden"])
	}
	d = readDiff(side{}, "here.json", "here.json")
	for _, name := range []string{"differences", "untested", "hidden", "setup_notes"} {
		if string(d[name]) != "[]" {
			t.Errorf("identical setups: %s = %s, want []", name, d[name])
		}
	}
	if _, code := b.whynot(side{}, "explain", b.dir+"/ci.json", b.dir+"/ci.json"); code != 2 {
		t.Errorf("explain on a setup with no command: exit %d, want 2", code)
	}
}

func TestDiffPathSameFoldersOrRepeated(t *testing.T) {
	needsUnix(t, "a PATH with colons")
	t.Parallel()
	b := newBox(t)
	if _, code := b.whynot(side{env: []string{"PATH=/usr/bin:/bin:/sbin"}}, "env", "-o", b.dir+"/a.json"); code != 0 {
		t.Fatal(code)
	}
	out, _ := b.whynot(side{env: []string{"PATH=/sbin:/bin:/usr/bin"}}, "diff", "a.json")
	for _, w := range []string{"same folders, in a different order", "folder 1: /sbin, but /usr/bin in a.json"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q\n%s", w, out)
		}
	}
	if _, code := b.whynot(side{env: []string{"PATH=/usr/bin:/bin:/usr/bin"}}, "env", "-o", b.dir+"/twice.json"); code != 0 {
		t.Fatal(code)
	}
	out, _ = b.whynot(side{env: []string{"PATH=/usr/bin:/bin"}}, "diff", "twice.json")
	if !strings.Contains(out, "same folders, but /usr/bin is listed once in this shell and twice in twice.json") {
		t.Errorf("missing the repeated-folder message\n%s", out)
	}
	if strings.Contains(out, "different order") {
		t.Errorf("repeated folder reported as a different order\n%s", out)
	}
}

func TestQuestions(t *testing.T) {
	for s, want := range map[string]bool{
		"Continue? [y/N] ": true, "Password:": true, "hi\r\nProceed (yes/no) ": true, "Overwrite?": true,
		"done\n": false, "": false, "50%": false, "question?\n": false,
		"Press any key to continue...": true, "Press [Enter] to continue…": true, "Hit enter when ready.": true,
		"Press [ENTER] to continue or Ctrl-c to cancel.": true, "Press Ctrl+C to quit": false,
		"Downloading...": false, "Compressing files...": false, "Entering directory": false, "Cache hit, reading...": false,
		"\r[=====>    ]": false, "\rReceiving objects: (50%)": false, "\r[=========>": false, "Building: ": false, "\r5/9 [00:01<00:02, 3.1it/s]": false,
		"Username for 'https://example.com': ": true, "Enter a name: ": true, "mysql> ": true, "Your choice [1]: ": true, "Password for sam: ": true,
	} {
		if asksQuestion(s) != want {
			t.Errorf("%q: want %v", s, want)
		}
	}
}

func TestStartupFileNeverQuoted(t *testing.T) {
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, ".zshrc"), []byte("# FOO=no\nexport FOO=s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := Context{Env: map[string]string{"HOME": d, "SHELL": "/bin/zsh"}}
	if got := whereSet(Factor{Kind: "env", Name: "FOO"}, good); got != "~/.zshrc line 2" {
		t.Error(got)
	}
	if got := whereSet(Factor{Kind: "env", Name: "OO"}, good); got != "" {
		t.Error("matched part of a name:", got)
	}
}

func TestWhereVariablesComeFrom(t *testing.T) {
	for _, c := range []struct {
		shell string
		files map[string]string
		want  string
	}{
		{"/bin/zsh", map[string]string{".bashrc": "export REGION=us\n", ".zshrc": "\nexport REGION=eu\n"}, "~/.zshrc line 2"},
		{"/bin/zsh", map[string]string{".bashrc": "export REGION=eu\n"}, ""}, // zsh never reads it
		{"/bin/zsh", map[string]string{".zshenv": "export REGION=eu\n", ".zshrc": "export REGION=eu\n"}, ""},
		{"/bin/bash", map[string]string{".bashrc": "REGION=eu ./other-job\n"}, ""}, // for one command
		{"/bin/bash", map[string]string{".bashrc": "REGION=eu\n"}, ""},             // not exported
		{"/bin/bash", map[string]string{".bashrc": "REGION=eu\nexport REGION\n"}, "~/.bashrc line 1"},
		{"/bin/bash", map[string]string{".bashrc": "export REGION=us\nexport REGION=eu # here\n"}, "~/.bashrc line 2"},
		{"/bin/bash", map[string]string{".bashrc": "export REGION=us\n"}, ""}, // so it comes from somewhere else
		{"/bin/bash", map[string]string{".bashrc": "export REGION=eu\nunset REGION\n"}, ""},
		{"/bin/bash", map[string]string{".bashrc": "work() {\n  export REGION=eu\n}\n"}, ""},
		{"/bin/bash", map[string]string{".bashrc": "echo \"export REGION=eu\"\nexport MSG='set REGION=eu'\n"}, ""},
		{"/bin/bash", map[string]string{".bashrc": "[ -n \"$A\" ] && export A=1 REGION=\"$(region)\"\n"}, "~/.bashrc line 1"},
		{"/bin/bash", map[string]string{".profile": "export REGION=eu\n", ".bash_profile": ""}, ""}, // only one of them is read
		{"/bin/bash", map[string]string{".profile": "export REGION=eu\n"}, "~/.profile line 1"},
		{"/usr/bin/fish", map[string]string{".config/fish/config.fish": "set -gx REGION eu\n"}, "~/.config/fish/config.fish line 1"},
		{"", map[string]string{".bashrc": "export REGION=eu\n"}, ""},
	} {
		b := newBox(t)
		for n, body := range c.files {
			b.write(n, body)
		}
		good := Context{Env: map[string]string{"HOME": b.dir, "SHELL": c.shell}}
		if got := whereSet(Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, good); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.shell, c.files, got, c.want)
		}
	}
	b := newBox(t)
	b.write(".zshrc", "alias x=/opt/tools/bin/x\nexport PATH=/usr/bin:$PATH\nexport PATH=\"$HOME/bin:$PATH\"\nexport PATH=/opt/tools/bin:$PATH\n")
	good := Context{Env: map[string]string{"HOME": b.dir, "SHELL": "/bin/zsh"}}
	for dir, want := range map[string]string{b.dir + "/bin": "~/.zshrc line 3", "/opt/tools/bin": "~/.zshrc line 4", "/opt/tools": "", "": ""} {
		if got := whereSet(Factor{Kind: "env", Name: "PATH", Add: []string{dir}}, good); got != want {
			t.Errorf("%s: got %q, want %q", dir, got, want)
		}
	}
}

func TestZdotdirStartupSources(t *testing.T) {
	needsUnix(t, "Unix shell paths")
	for _, c := range []struct {
		name, shell, dir, file, want string
	}{
		{"zsh home folder", "/bin/zsh", "z", "z/.zshrc", "~/z/.zshrc line 1"},
		{"zsh home zshenv", "/bin/zsh", "z", ".zshenv", "~/.zshenv line 1"},
		{"zsh directory zshenv", "/bin/zsh", "z", "z/.zshenv", "~/z/.zshenv line 1"},
		{"bash ignores ZDOTDIR", "/bin/bash", "z", ".bashrc", "~/.bashrc line 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBox(t)
			b.write(c.file, "export REGION=eu\n")
			good := Context{Env: map[string]string{"HOME": b.dir, "SHELL": c.shell, "ZDOTDIR": filepath.Join(b.dir, c.dir)}}
			if got := whereSet(Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, good); got != c.want {
				t.Errorf("whereSet = %q, want %q", got, c.want)
			}
		})
	}
	home := newBox(t)
	outside := newBox(t)
	outside.write(".zshrc", "export REGION=eu\n")
	good := Context{Env: map[string]string{"HOME": home.dir, "SHELL": "/bin/zsh", "ZDOTDIR": outside.dir}}
	f := Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}
	if got, want := whereSet(f, good), filepath.Join(outside.dir, ".zshrc")+" line 1"; got != want {
		t.Errorf("whereSet = %q, want %q", got, want)
	}
	home.write("bad\nfolder/.zshrc", "export REGION=eu\n")
	good.Env["ZDOTDIR"] = filepath.Join(home.dir, "bad\nfolder")
	if got := whereSet(f, good); got != "" {
		t.Error("whereSet returned a path with a control character")
	}
}

func TestFishStartupSources(t *testing.T) {
	needsUnix(t, "paths with forward slashes")
	const config = ".config/fish/config.fish"
	const first = ".config/fish/conf.d/10-tools.fish"
	const second = ".config/fish/conf.d/20-other.fish"
	for _, c := range []struct {
		name   string
		files  map[string]string
		factor Factor
		want   string
	}{
		{"config", map[string]string{config: "set -gx REGION eu\n"}, Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, "~/" + config + " line 1"},
		{"conf.d", map[string]string{first: "\nset -gx REGION eu\n"}, Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, "~/" + first + " line 2"},
		{"PATH", map[string]string{first: "fish_add_path ~/tools\n"}, Factor{Kind: "env", Name: "PATH", Good: ptr("/usr/bin"), Add: []string{"HOME/tools"}}, "~/" + first + " line 1"},
		{"two conf.d files", map[string]string{first: "set -gx REGION eu\n", second: "set -gx REGION eu\n"}, Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, ""},
		{"conf.d and config", map[string]string{first: "set -gx REGION eu\n", config: "set -gx REGION eu\n"}, Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, ""},
		{"ignore other extensions", map[string]string{".config/fish/conf.d/tools.txt": "set -gx REGION eu\n"}, Factor{Kind: "env", Name: "REGION", Good: ptr("eu")}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBox(t)
			for name, body := range c.files {
				b.write(name, body)
			}
			for i, folder := range c.factor.Add {
				c.factor.Add[i] = strings.ReplaceAll(folder, "HOME", b.dir)
			}
			good := Context{Env: map[string]string{"HOME": b.dir, "SHELL": "/usr/bin/fish"}}
			if got := whereSet(c.factor, good); got != c.want {
				t.Errorf("whereSet = %q, want %q", got, c.want)
			}
			for _, place := range []string{"cron", "ssh"} {
				got := notes([]Factor{c.factor}, Result{}, good, place, true)
				if c.want == "" {
					if len(got) != 0 {
						t.Errorf("unexpected Why for %s: %q", place, got)
					}
					continue
				}
				want := c.factor.Name + " comes from " + c.want + ". Fish reads that file at startup, even without a terminal."
				if len(got) != 1 || got[0] != want {
					t.Errorf("notes for %s = %q, want %q", place, got, want)
				}
			}
		})
	}
	b := newBox(t)
	b.write(second, "set -gx REGION eu\n")
	b.write(first, "set -gx REGION eu\n")
	b.write(config, "set -gx REGION eu\n")
	b.write(".config/fish/conf.d/not-fish.txt", "ignored\n")
	if got := strings.Join(startupFiles("fish", b.dir), "|"); got != first+"|"+second+"|"+config {
		t.Errorf("startup order = %q", got)
	}
}

func TestManagerStartupHints(t *testing.T) {
	needsUnix(t, "paths with forward slashes")
	for _, c := range []struct{ dir, setup string }{
		{".bun/bin", "export BUN_INSTALL=\"$HOME/.bun\"\nexport PATH=\"$BUN_INSTALL/bin:$PATH\""},
		{".deno/bin", "export DENO_INSTALL=\"$HOME/.deno\"\nexport PATH=\"$DENO_INSTALL/bin:$PATH\""},
		{"miniconda3/envs/3.12/bin", "conda activate 3.12"},
	} {
		b := newBox(t)
		b.write(".bashrc", "# tools\n"+c.setup+"\n")
		dir := filepath.Join(b.dir, c.dir)
		good := Context{Env: map[string]string{"HOME": b.dir, "SHELL": "/bin/bash"}}
		if got := whereSet(Factor{Kind: "env", Name: "PATH", Add: []string{dir}}, good); got != "~/.bashrc line 2" {
			t.Errorf("%s: got %q, want ~/.bashrc line 2", c.dir, got)
		}
		if got := versionedBy(dir); got != "" {
			t.Errorf("%s: unexpected version warning for %s", c.dir, got)
		}
	}
}

func TestFolderOfOneVersion(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/sam/.bun/1.2/bin":                           "",
		"/home/sam/.deno/2.0/bin":                          "",
		"/home/user1/.volta/bin":                           "",
		"/home/user1/.volta/tools/image/node/20.0.0/bin":   "volta",
		"/home/sam/.nvm/versions/node/v24.1.0/bin":         "nvm",
		"/home/sam2/.pyenv/shims":                          "",
		"/home/sam/.pyenv/versions/3.12.1/bin":             "pyenv",
		"/run/user/1000/fnm_multishells/123_456/bin":       "",
		"/home/sam/.local/share/mise/installs/go/1.26/bin": "mise",
		"/opt/homebrew/opt/python@3.12/bin":                "",
		"/srv/app2/bin":                                    "",
	} {
		if got := versionedBy(dir); got != want {
			t.Errorf("%s: got %q, want %q", dir, got, want)
		}
	}
}

func TestEmptyTimeZoneIsUTC(t *testing.T) {
	c := Context{Env: map[string]string{"TZ": ""}, Zone: "Asia/Dhaka"}
	if got := c.zone(); got != "UTC" {
		t.Errorf("TZ= : got %q", got)
	}
	delete(c.Env, "TZ")
	if got := c.zone(); got != "Asia/Dhaka" {
		t.Errorf("no TZ: got %q", got)
	}
}
