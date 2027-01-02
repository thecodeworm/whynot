package main

import (
	"strings"
	"testing"
)

func TestSudoClue(t *testing.T) {
	for output, want := range map[string]string{
		"sudo: a terminal is required to read the password; either use the -S option": "nobody can type one",
		"sudo: a password is required":                                       "nobody can type one",
		"sudo: no tty present and no askpass program specified":              "nobody can type one",
		"sudo: sorry, you must have a tty to run sudo":                       "nobody can type one",
		"su: must be run from a terminal":                                    "nobody can type one",
		"dev is not in the sudoers file.":                                    "may not use sudo",
		"Sorry, user dev is not allowed to execute '/bin/x' as root on box.": "may not use sudo",
		"sudo: faketool: command not found":                                  "can miss `faketool`",
		"install.sh: This script must be run as root":                        "wants to run as root",
		"you must be root":                                                   "wants to run as root",
		"E: Could not open lock file - are you root?":                        "wants to run as root",
		"error: the root folder must be set":                                 "",
		"this page needs rooting out":                                        "",
		"sudo works":                                                         "",
	} {
		if got := sudoClue(output); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

func TestSudoIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("inner.sh", "#!/bin/sh\necho 'sudo: a password is required' >&2\nexit 1\n")
	b.write("job.sh", "#!/bin/sh\n./inner.sh\n")
	out, code := b.whynot(side{}, "cron", "--yes", "--", "./job.sh")
	if code != 3 || !strings.Contains(out, "A clue, not proven: something in the command uses sudo") {
		t.Errorf("exit %d\n%s", code, out)
	}
	b.write("log.txt", "sudo: faketool: command not found\n")
	if out, _ = b.whynot(side{}, "summary", "--exit", "1", "log.txt"); !strings.Contains(out, "sudo uses its own PATH") {
		t.Error(out)
	}
	// Never suggest putting a password on the command line.
	b.write("ask.sh", "#!/bin/sh\nprintf '[sudo] password for dev: '\nread -r a\n")
	out, code = b.whynot(side{tty: true}, "cron", "--yes", "--timeout", "4s", "--", "./ask.sh")
	if code != 3 || !strings.Contains(out, "root's crontab") || strings.Contains(out, "--input") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestDetectPlaceSudo(t *testing.T) {
	if got := detectPlace(map[string]string{"SUDO_COMMAND": "/tmp/r.sh"}); got != "sudo" {
		t.Fatalf("detectPlace(SUDO_COMMAND) = %q, want %q", got, "sudo")
	}
	if got := detectPlace(map[string]string{"SSH_CONNECTION": "1.2.3.4 22 5.6.7.8 22"}); got != "ssh" {
		t.Fatalf("detectPlace(SSH_CONNECTION) = %q, want %q", got, "ssh")
	}
	// Cron keeps precedence even when a cron job runs sudo.
	if got := detectPlace(map[string]string{"CI": "true", "SUDO_COMMAND": "/tmp/r.sh"}); got != "ci" {
		t.Fatalf("detectPlace(CI + SUDO_COMMAND) = %q, want %q", got, "ci")
	}
}

func TestSudoEnvFix(t *testing.T) {
	needsUnix(t, "lines for a Unix shell")
	strp := func(s string) *string { return &s }

	region := Factor{Kind: "env", Name: "REGION", Good: strp("eu"), Bad: nil}
	got := fix(region, "sudo", Context{}, "")
	if !strings.Contains(got, "export REGION=eu") || !strings.Contains(got, "sudo --preserve-env=REGION") || !strings.Contains(got, "SETENV") || !strings.Contains(got, "sudo REGION=eu") || strings.Contains(got, "ssh") {
		t.Fatalf("REGION sudo fix = %q", got)
	}

	pathFactor := Factor{Kind: "env", Name: "PATH", Good: strp("/custom/bin:/usr/bin"), Bad: strp("/usr/bin"), Add: []string{"/custom/bin"}}
	gotPath := fix(pathFactor, "sudo", Context{}, "mytool")
	if !strings.Contains(gotPath, "full path") || !strings.Contains(gotPath, "can reset PATH") || !strings.Contains(gotPath, "secure_path") || !strings.Contains(gotPath, "mytool") {
		t.Fatalf("PATH sudo fix = %q", gotPath)
	}

	// Secret values must never appear in the suggested command.
	const secretVal = "super-secret-token-xyz-123"
	tok := Factor{Kind: "env", Name: "API_TOKEN", Good: strp(secretVal), Bad: nil, Hidden: true}
	gotSecret := fix(tok, "sudo", Context{}, "")
	if strings.Contains(gotSecret, secretVal) || !strings.Contains(gotSecret, "--preserve-env=API_TOKEN") || !strings.Contains(gotSecret, "SETENV") {
		t.Fatalf("secret sudo fix = %q", gotSecret)
	}
}
