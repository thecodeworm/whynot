package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
				".nvm/versions/node/v24.1.0/bin/node": "#!/bin/sh\necho v24\n",
				".bashrc":                             "# nvm\nexport NVM_DIR=\"$HOME/.nvm\"\n. \"$NVM_DIR/nvm.sh\"\n",
				"job.sh":                              "#!/bin/sh\nnode\n"},
			side{env: []string{"PATH=/usr/bin:/bin:@/.nvm/versions/node/v24.1.0/bin"}},
			[]string{"cron", "--yes", "--", "./job.sh"}, 1,
			[]string{"so `node` is not found", "(exit 127)", "PATH comes from ~/.bashrc line 2", "one version from nvm", "PATH=/usr/bin:/bin:@/.nvm"}},
		{"cron: script reads a file next to it",
			map[string]string{"proj/job.sh": "#!/bin/sh\ncat config.txt\n", "proj/config.txt": "x"},
			side{cwd: "proj"},
			[]string{"cron", "--yes", "--", "@/proj/job.sh"}, 1,
			[]string{"it runs in @ instead of @/proj", "cd @/proj && ...", `cd "$(dirname "$0")"`}},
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
			[]string{"it runs in @/repo instead of @/repo/web"}},
		{"ci: a tool that is only on this machine",
			map[string]string{"tools/faketool": "#!/bin/sh\necho hi\n", "job.sh": "#!/bin/sh\nfaketool\n"},
			side{env: []string{"PATH=@/tools:/usr/bin:/bin"}},
			[]string{"ci", "--yes", "--", "./job.sh"}, 1,
			[]string{"install `faketool` in an earlier step"}},
		{"ssh: variable exported in .bashrc",
			map[string]string{".bashrc": "case $- in *i*) ;; *) return;; esac\nexport REPORT_REGION=eu-west-1\n", "job.sh": "#!/bin/sh\nset -u\necho \"$REPORT_REGION\"\n"},
			side{env: []string{"SHELL=/bin/bash", "REPORT_REGION=eu-west-1"}},
			[]string{"ssh", "--yes", "--", "./job.sh"}, 1,
			[]string{"REPORT_REGION is not set where it fails", "comes from ~/.bashrc line 2. Only a terminal loads that file", "export REPORT_REGION=eu-west-1"}},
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
		{"nothing wrong", nil, side{}, []string{"ci", "--yes", "--", "true"}, 0, []string{"It works there too"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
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
				if w = strings.ReplaceAll(w, "@", b.dir); !strings.Contains(out, w) {
					t.Errorf("missing %q", w)
				}
			}
			t.Log("\n" + out)
		})
	}
}

// Checked without running anything, because CI machines often have Node already.
func TestSuggestsSetupAction(t *testing.T) {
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
	if _, code := b.whynot(side{}, "explain", b.dir+"/ci.json", b.dir+"/ci.json"); code != 2 {
		t.Errorf("explain on a setup with no command: exit %d, want 2", code)
	}
}

func TestQuestions(t *testing.T) {
	for s, want := range map[string]bool{
		"Continue? [y/N] ": true, "Password:": true, "hi\r\nProceed (yes/no) ": true, "Overwrite?": true,
		"done\n": false, "": false, "50%": false, "question?\n": false,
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
	if got := whereSet(Factor{Kind: "env", Name: "FOO"}, d); got != "~/.zshrc line 2" {
		t.Error(got)
	}
	if got := whereSet(Factor{Kind: "env", Name: "OO"}, d); got != "" {
		t.Error("matched part of a name:", got)
	}
}
