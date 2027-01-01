package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

func TestSummaryClueFile(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	for _, log := range []string{"nosuchtool: command not found\r\nextra=bad\n", "something went wrong\n"} {
		b.write("log.txt", log)
		want, _ := b.whynot(side{}, "summary", "--exit", "127", "log.txt")
		out, code := b.whynot(side{}, "summary", "--exit", "127", "--clue-file", "clue", "log.txt")
		if code != 0 || out != want {
			t.Fatalf("exit %d, report changed:\n%s", code, out)
		}
		data, err := os.ReadFile(b.dir + "/clue")
		if err != nil {
			t.Fatal(err)
		}
		clue := string(data)
		if strings.Contains(log, "nosuchtool") {
			if !strings.Contains(clue, "`nosuchtool`") || strings.ContainsAny(clue, "\r\n") ||
				!strings.Contains(out, "**A clue, not proven:** "+clue+"\n") {
				t.Errorf("unexpected clue %q", clue)
			}
		} else if clue != "" {
			t.Errorf("previous clue was not cleared: %q", clue)
		}
	}
}

func TestSummaryOutputCannotEscape(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("log.txt", "```\n````\n</details><img src=x>\n::error::boom\n\x1b[31mred\x1b[0m\n::add-mask::zzz\n")
	out, code := b.whynot(side{}, "summary", "--exit", "7", "log.txt")
	if code != 0 || !strings.Contains(out, "(exit 7)") || !strings.Contains(out, "found no clue") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	// Everything from the output is between fences longer than any inside it.
	want := "`````text\n```\n````\n</details><img src=x>\n::error::boom\nred\n`````\n"
	if !strings.Contains(out, want) {
		t.Errorf("got\n%s", out)
	}
}

// A title that is never finished must not hide the lines after it.
func TestSummaryTitles(t *testing.T) {
	for _, tc := range []struct{ output, want string }{
		{"\x1b]0;building\nerror: disk full\npassword=swordfish99\n", "error: disk full|password=[hidden]"},
		{"\x1b]0;building\r\nerror: disk full\r\n", "error: disk full"},
		{"\x1b]0;building\x07one\n\x1b]0;done\x1b\\two\n", "one|two"},
		{"a \x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ b\n", "a link b"},
	} {
		if got := strings.Join(outputTail(tc.output, nil), "|"); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.output, got, tc.want)
		}
	}
}

func TestSummaryHidesSecrets(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("log.txt", "using hunter2hunter2 now\nurl https://me:pa55word@example.com/x\npassword=swordfish99\n"+
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----\nlast line\n")
	out, code := b.whynot(side{env: []string{"API_TOKEN=hunter2hunter2"}}, "summary", "log.txt")
	if code != 0 || !strings.Contains(out, "using [hidden] now") || !strings.Contains(out, "last line") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, secret := range []string{"hunter2", "pa55word", "swordfish", "b3BlbnNz"} {
		if strings.Contains(out, secret) {
			t.Errorf("%s was printed\n%s", secret, out)
		}
	}
	// A short secret inside a longer one must not leave the rest of it.
	env := map[string]string{"API_KEY": "abcd"}
	for _, l := range []string{"ghp_0123456789abcdefghijklmnopqrstuvwxyzAB", "x-0123456789abcdefghij", "Authorization: Bearer 0123456789xyz"} {
		if got := strings.Join(outputTail("got "+l+" end\n", env), " "); strings.Contains(got, "0123") || strings.Contains(got, "efgh") {
			t.Errorf("%q", got)
		}
	}
	// The start of a key can be cut off.
	if got := outputTail("MIIEowIBAAKCAQ\n-----END RSA PRIVATE KEY-----\ndone\n", nil); strings.Contains(strings.Join(got, " "), "MIIE") {
		t.Errorf("%q", got)
	}
}

type cutCase struct{ name, text, want string }

// cutCases are texts for something that keeps only the last limit bytes, and
// what has to be left of them.
func cutCases(limit int) []cutCase {
	token := "ghp_" + "0123456789abcdefghijklmnopqrstuvwxyz"
	full := "the first line\n" + strings.Repeat(".", limit-len("the first line\n"))
	long := strings.Repeat(token, limit/len(token)+1)
	cases := []cutCase{
		{"smaller than the limit", "the first line\nthe last line", "the first line\nthe last line"},
		{"as big as the limit", full, full},
		{"one line longer than the limit", long, ""},
		{"a line longer than the limit, then another", long + "\nthe last line\n", "the last line\n"},
	}
	for _, n := range []int{1, len(token) / 2, len(token) - 1} {
		half := token[n:] + " was refused\n" // what the cut leaves of the line
		whole := "the first whole line\n"
		whole += strings.Repeat(".", limit-len(half)-len(whole))
		cases = append(cases, cutCase{fmt.Sprintf("cut after %d bytes of a token", n),
			"an earlier line\nlogin with " + token[:n] + half + whole, whole})
	}
	return cases
}

// opening is enough of a long text for an error message.
func opening(s string) string { return s[:min(len(s), 60)] }

// Half a token does not look like one, so nothing would hide it.
func TestReadEndNeverShowsHalfASecret(t *testing.T) {
	t.Parallel()
	for _, tc := range cutCases(outputBytes) {
		t.Run(tc.name, func(t *testing.T) {
			log := t.TempDir() + "/log.txt"
			if err := os.WriteFile(log, []byte(tc.text), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := readEnd(log, outputBytes)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %d bytes that start with %q, want %d that start with %q", len(got), opening(got), len(tc.want), opening(tc.want))
			}
		})
	}
}

// The same for the errors that record keeps, which arrive in pieces.
func TestTailNeverShowsHalfASecret(t *testing.T) {
	t.Parallel()
	for _, tc := range cutCases(tailSize) {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{7, 1000, tailSize - 1, tailSize + 1} {
				var end tail
				// The struct hides WriteTo, which would write it all at once.
				from := struct{ io.Reader }{strings.NewReader(tc.text)}
				if _, err := io.CopyBuffer(&end, from, make([]byte, size)); err != nil {
					t.Fatal(err)
				}
				if got := end.String(); got != tc.want {
					t.Errorf("in pieces of %d: got %d bytes that start with %q, want %d that start with %q", size, len(got), opening(got), len(tc.want), opening(tc.want))
				}
			}
		})
	}
}

// A secret cut in half would get past GitHub's masking.
func TestSummaryNeverCutsValues(t *testing.T) {
	long := strings.Repeat("s", 90)
	got := outputTail("a "+strings.Repeat("x", 990)+" "+long+"\nshort "+long+"\n", nil)
	if len(got) != 2 || strings.Contains(got[0], "sss") || got[1] != "short "+long {
		t.Errorf("%q", got)
	}
	s := Snapshot{Context: Context{Env: map[string]string{"REGION": long}}}
	if d := setupDiff(s, Snapshot{}, "REGION: unbound"); strings.Contains(d, "sss") || !strings.Contains(d, "too long") {
		t.Error(d)
	}
}

func TestSummaryClue(t *testing.T) {
	needsUnix(t, "ls")
	c := Context{Env: map[string]string{"PATH": "/usr/bin:/bin"}, Cwd: "/"}
	for _, tc := range []struct {
		code         int
		output, want string // want "" means no clue
	}{
		{127, "x.sh: line 2: nosuchtool: command not found", "`nosuchtool` was not found"},
		{127, "sh: 1: nosuchtool: not found", "`nosuchtool`"},
		{1, "sh: 1: [[: not found", "bash syntax"},
		{127, "sh: 1: mapfile: not found", "bash syntax"},
		{127, "sh: 1: readarray: not found", "bash syntax"},
		{127, "sh: 1: let: not found", "bash syntax"},
		{127, "sh: line 0: typeset: not found", "bash syntax"},
		{127, "sh: 1: popd: not found", "bash syntax"},
		{2, "sh: 1: read: Illegal option -a", "bash syntax"},
		{2, "sh: read: line 0: illegal option -a", "bash syntax"},
		{2, "sh: 1: set: Illegal option -o pipefail", "bash syntax. Try `#!/bin/bash` as the first line of the script. If it is there already"},
		{2, "tool: Illegal option -a", ""},
		{127, "sh: 1: outlet: not found", "`outlet` was not found"},
		{128, "git@github.com: Permission denied (publickey).", "SSH key"},
		{255, "sam@host: Permission denied (publickey,password).", "SSH key"},
		{255, "Host key verification failed.\r\nfatal: Could not read from remote repository.", "known_hosts"},
		{127, "<img>nosuchtool: not found", "`nosuchtool`"}, // never more than a plain name
		{1, "user 42: not found", ""},                       // not a missing program
		{127, "ls: command not found", ""},                  // it is installed
		{1, "UnicodeEncodeError: 'ascii' codec can't encode character '\\u2713' in position 0: ordinal not in range(128)", "LANG=C.UTF-8"},
		{1, "bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)", "LC_ALL=C.UTF-8"},
		{1, "bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)\nUnicodeEncodeError: 'ascii' codec can't encode character '\\u2713' in position 0: ordinal not in range(128)", "Python"},
		{1, "job.sh: line 1: APP_REGION: unbound variable", "`APP_REGION` is not set here"},
		{1, "job.sh: 1: APP_REGION: parameter not set", "`APP_REGION` is not set here"},
		{1, "job.sh: 1: APP_REGION: parameter not set or null", "`APP_REGION` is not set here"},
		{1, "bash: line 1: APP_REGION: parameter null or not set", "`APP_REGION` is not set here"},
		{1, "sh: APP_REGION: parameter not set or null", "`APP_REGION` is not set here"},
		{1, "KeyError: 'APP_REGION'", ""}, // a dictionary, not the environment
		{1, "something else went wrong", ""},
	} {
		got := summaryClue(tc.code, tc.output, c)
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) || strings.Contains(got, "<") {
			t.Errorf("%q: got %q, want %q", tc.output, got, tc.want)
		}
	}
	// A setlocale warning must not hide a missing-program clue.
	empty := t.TempDir()
	got := summaryClue(127, "bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)\nbash: node: command not found", Context{Env: map[string]string{"PATH": empty}, Cwd: empty})
	if !strings.Contains(got, "`node` was not found") || strings.Contains(got, "not installed on this machine") {
		t.Errorf("setlocale warning hid node clue: %q", got)
	}
}

func TestSummaryClueSignalExit(t *testing.T) {
	for _, tc := range []struct {
		code         int
		output, want string
	}{
		{137, "", "SIGKILL"},
		{137, "Killed\n", "SIGKILL"},
		{143, "", "SIGTERM"},
		{143, "Terminated\n", "SIGTERM"},
		{137, "job.sh: line 1: APP_REGION: unbound variable", "`APP_REGION` is not set here"},
		{143, "bash: warning: setlocale: LC_ALL: cannot change locale (en_US.UTF-8)", "LC_ALL=C.UTF-8"},
		{1, "", ""},
	} {
		got := summaryClue(tc.code, tc.output, Context{})
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("exit %d with %q: got %q, want %q", tc.code, tc.output, got, tc.want)
		}
	}
}

func TestSummarySetup(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	laptop := side{env: []string{"APP_REGION=eu", "ONLY_THERE=1", "API_TOKEN=hunter2hunter2", "MODE=fast", "TZ=Asia/Dhaka"}}
	if out, code := b.whynot(laptop, "env", "-o", "works.json"); code != 0 {
		t.Fatal(out)
	}
	b.write("log.txt", "job.sh: line 2: APP_REGION: unbound variable\n")
	out, code := b.whynot(side{env: []string{"MODE=slow", "TZ=UTC"}}, "summary", "--setup", "works.json", "log.txt")
	if code != 0 {
		t.Fatal(out)
	}
	for _, want := range []string{
		"APP_REGION           eu                           not set   <- named in the output",
		"Asia/Dhaka", "ONLY_THERE", "API_TOKEN", "MODE", "None of these is proven"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "hunter2") || strings.Contains(out, "fast") {
		t.Errorf("shows a value it should not\n%s", out)
	}

	os.WriteFile(b.dir+"/bad.json", []byte("<script>"), 0o600)
	out, code = b.whynot(side{}, "summary", "--setup", "bad.json", "log.txt")
	if code != 0 || !strings.Contains(out, "Could not read the setup file") || strings.Contains(out, "<script>") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// A variable that this environment has with a value gets no "not set" clue: the
// message is then about another shell or about the script itself.
func TestSummaryClueUnsetOnlyWhenMissing(t *testing.T) {
	set := Context{Env: map[string]string{"PATH": "/usr/bin:/bin", "APP_REGION": "eu-west-1"}, Cwd: "/"}
	if got := summaryClue(1, "job.sh: line 1: APP_REGION: unbound variable", set); got != "" {
		t.Errorf("a variable that is set got a clue: %q", got)
	}
	empty := Context{Env: map[string]string{"PATH": "/usr/bin:/bin", "APP_REGION": ""}, Cwd: "/"}
	got := summaryClue(1, "job.sh: line 1: APP_REGION: unbound variable", empty)
	if !strings.Contains(got, "`APP_REGION` is not set here") {
		t.Errorf("an empty variable must get the clue: %q", got)
	}
	if strings.Contains(got, "eu-west-1") {
		t.Errorf("a value reached the clue: %q", got)
	}
}
