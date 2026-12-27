package main

import (
	"fmt"
	"regexp"
)

var (
	sudoPrompt   = regexp.MustCompile(`^\[sudo[^\]]*\]`)
	sudoPassword = regexp.MustCompile(`sudo: (?:a terminal is required to read the password|a password is required|no tty present and no askpass|sorry, you must have a tty|interactive authentication is required)|su: must be run from a terminal`)
	sudoRefused  = regexp.MustCompile(`is not in the sudoers file|is not allowed to (?:execute|run) .+ as `)
	sudoPath     = regexp.MustCompile(`sudo: ([\w.+-]+): command not found`)
	needsRoot    = regexp.MustCompile(`(?i)\bmust be (?:run |executed )?(?:as |by |with )?(?:the )?(?:root|superuser)\b|\bare you root\?|\b(?:requires?|needs?) (?:to be run as )?root\b|\b(?:please|only) run (?:this )?(?:script )?as root\b`)
)

const sudoFix = "Run the whole job as root, such as from root's crontab, or let this account run only that command without a password (sudo visudo)."

// sudoClue explains sudo and root errors. They often come from a script that
// another script runs, so the command itself may not mention sudo.
func sudoClue(output string) string {
	if m := sudoPath.FindStringSubmatch(output); m != nil {
		return fmt.Sprintf("sudo uses its own PATH, so it can miss `%s` even when your shell finds it. Give sudo the full path.", m[1])
	}
	switch {
	case sudoRefused.MatchString(output):
		return "this account may not use sudo for that. Someone with root has to allow it (sudo visudo)."
	case sudoPassword.MatchString(output):
		return "something in the command uses sudo or su, which wants a password, and nobody can type one. " + sudoFix
	case needsRoot.MatchString(output):
		return "something in the command wants to run as root. It can be a script that this one runs."
	}
	return ""
}

var (
	keyRefused  = regexp.MustCompile(`Permission denied \((?:[\w-]+,)*(?:publickey|password|keyboard-interactive)\b`)
	hostUnknown = regexp.MustCompile(`Host key verification failed|REMOTE HOST IDENTIFICATION HAS CHANGED`)
)

// sshClue explains a login that failed. The words look like a file that this
// account may not use, but there is no such file.
func sshClue(output string) string {
	switch {
	case keyRefused.MatchString(output):
		return "the server refused the login, so this account has no SSH key here that the server accepts. " +
			"Cron and CI do not have the SSH agent from your terminal, so a key that only the agent holds, or one with a passphrase, does not work there."
	case hostUnknown.MatchString(output):
		return "ssh does not trust the server's host key: it is not in the `known_hosts` file of this account, or it has changed. " +
			"In a terminal ssh would ask, but nobody can answer in cron or CI. Check the key, then add it to that file."
	}
	return ""
}
