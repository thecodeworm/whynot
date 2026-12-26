package main

import (
	"regexp"
	"sort"
	"strings"
)

var secretName = regexp.MustCompile(`(?i)(secret|token|passw|passphrase|credential|cookie|api_?key|access_?key|private|authorization|bearer|webhook|auth_config|conn(ection)?_str|(^|_)(key|auth|pat|dsn|pass|jwt|otp|sig|signature|salt)$|_pwd$)`)

var secretValue = regexp.MustCompile(strings.Join([]string{
	`://[^/\s@]*:[^/\s@]+@`, `://[^/\s@:]{20,}@`, // a password or token in a URL
	`\bgh[pousr]_\w{16,}`, `github_pat_\w+`, `\bglpat-[\w-]+`,
	`\bsk-[\w-]{16,}`, `\b[rs]k_(live|test)_\w+`, `\bwhsec_\w+`,
	`\b(AKIA|ASIA)[0-9A-Z]{12,}`, `\bAIza[\w-]{20,}`, `\bya29\.[\w-]+`, `\bAccountKey=`,
	`\bxox[abeoprs]-`, `\bxapp-\d`, `hooks\.slack\.com/(services|workflows|triggers)/\w`, `discord(app)?\.com/api/webhooks/\d`,
	`\bnpm_\w{30,}`, `\bpypi-[\w-]{16,}`, `\bdckr_pat_[\w-]+`, `\bhf_[A-Za-z]{20,}`, `\bdop_v1_\w+`, `\bshp(at|ca|pa|ss)_\w+`, `\bSG\.[\w-]{16,}\.`,
	`\beyJ[\w-]+\.[\w-]+\.`, `(?i:\bbearer\s+[\w.~+/=-]{8,})`,
	`-----BEGIN `, `AGE-SECRET-KEY-`,
}, "|"))

var (
	assignment = regexp.MustCompile(`(?i)((password|passwd|secret|token|api_?key|access_?key)["']?\s*[=:]\s*)\S{6,}`)
	authHeader = regexp.MustCompile(`(?i)(authorization["']?\s*[=:]\s*["']?)(bearer |basic |token )?\s*\S+`)
	keyStart   = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`)
	keyEnd     = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY`)
)

const hiddenLine = "[a line that looks like it holds a secret is hidden]"

func isSecret(name, value string) bool {
	return secretName.MatchString(name) || secretValue.MatchString(value)
}

// looksRandom tells a real secret from a word like "production", which other
// variables can hold too.
func looksRandom(v string) bool {
	return len(v) >= 8 && strings.ContainsAny(v, "0123456789") && !strings.HasPrefix(v, "/")
}

// redact takes out secret-looking variables, others that hold a copy of one,
// and secrets in the saved error text.
func (s *Snapshot) redact() {
	s.Redacted = nil
	s.Context = s.Context.clone()
	secrets := map[string]string{}
	for k, v := range s.Context.Env {
		if isSecret(k, v) {
			secrets[k] = v
		}
	}
	copies := map[string]string{}
	for k, v := range s.Context.Env {
		if _, ok := secrets[k]; ok || k == "PATH" || k == "HOME" {
			continue
		}
		for _, secret := range secrets {
			if looksRandom(secret) && strings.Contains(v, secret) {
				copies[k] = v
			}
		}
	}
	s.Stderr = hideSecrets(s.Stderr, secrets)
	for _, m := range []map[string]string{secrets, copies} {
		for k := range m {
			s.Redacted = append(s.Redacted, k)
			delete(s.Context.Env, k)
		}
	}
	sort.Strings(s.Redacted)
}

// hideSecrets makes a command's output safe to save or show again. env is the
// environment the command had.
func hideSecrets(output string, env map[string]string) string {
	var values []string
	for k, v := range env {
		if isSecret(k, v) {
			for _, part := range strings.Split(v, "\n") {
				if part = strings.TrimSpace(part); len(part) >= 4 && part != hiddenValue {
					values = append(values, part)
				}
			}
		}
	}
	// Longest first, so one secret inside another does not leave the rest.
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	// Hide the whole word around a secret. It can be part of a longer one that
	// GitHub would mask, but only if all of it is there.
	var secrets []*regexp.Regexp
	for _, v := range values {
		secrets = append(secrets, regexp.MustCompile(`\S*`+regexp.QuoteMeta(v)+`\S*`))
	}

	var out []string
	inKey := false
	for _, l := range strings.Split(output, "\n") {
		switch {
		case keyStart.MatchString(l):
			inKey = !keyEnd.MatchString(l)
			l = hiddenLine
		case keyEnd.MatchString(l):
			if !inKey { // the start was cut off, so hide everything before
				out = nil
			}
			inKey, l = false, hiddenLine
		case inKey, strings.Contains(l, "::add-mask::"):
			continue
		}
		// Look for known kinds of secret first, while the line is still whole.
		if secretValue.MatchString(l) {
			l = hiddenLine
		}
		for _, re := range secrets {
			l = re.ReplaceAllLiteralString(l, "[hidden]")
		}
		// "get-token: command not found" names a program, not a token.
		if !strings.Contains(l, "not found") {
			l = assignment.ReplaceAllString(l, "${1}[hidden]")
		}
		l = authHeader.ReplaceAllString(l, "${1}${2}[hidden]")
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
