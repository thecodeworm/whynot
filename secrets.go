package main

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var secretName = regexp.MustCompile(`(?i)(secret|token|passw|passphrase|credential|cookie|api_?key|access_?key|private|authorization|bearer|webhook|auth_config|conn(ection)?_str|(^|_)(key|auth|pat|dsn|pass|jwt|otp|sig|signature|salt)$|_pwd$)`)

var secretValue = regexp.MustCompile(strings.Join([]string{
	`[\w.-]+:[^\s@]+@(tcp|unix)\(`,               // the same for a MySQL driver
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
	keyStart = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY`)

	// A name that has a secret after it, and what stands between them. The
	// second group needs a = sign, because its words are common in messages.
	secretField = regexp.MustCompile(`(?i)(?:(authorization|cookies?|passwords?|passwd|passphrase|secret|token|` +
		`(?:api|access|auth|account|private|secret|signing|subscription|encryption|functions|master|shared)[-_ ]?key(?:[-_]id)?)` +
		`(\\*["']?\s*(?:=>|:=|==?|:)\s*)|((?:\b|_)(?:pwd|pass|sig)|[?&](?:key|code)|credentials?|signature)(\\*["']?\s*=\s*))`)
	secretOption = regexp.MustCompile(`(?i)(?:^|[\s"'=(])--?[\w-]*(?:password|passwd|passphrase|token|secret|cookie|(?:api|access|auth|private)[-_]?key)\s+`)
	basicAuth    = regexp.MustCompile(`(?i)\bbasic\s+([\w+/-]{4,}={0,2})`)

	// What ends a value that has spaces in it, such as "port=" or "-x".
	nextField = regexp.MustCompile(`^(--?[A-Za-z]|[|&;<>]|[\w.-]+=)`)

	// Errors about a program or a file whose name ends in a word like "token".
	aboutName = regexp.MustCompile(`^line \d{1,5}: |^/\S*: bad interpreter\b|^error while loading shared libraries: |` +
		`(?i:^(?:illegal|invalid|unrecognized|unknown|bad) option(?: --)? ['"‘` + "`" + `]?[\w-]+['"’]?$)`)
	numbered = regexp.MustCompile(`^\d{1,4}: `) // dash and zsh give the line like this

	// The parts of an error such as "open /x/key.pem: permission denied". Each
	// has to match in full: anything else could be the secret.
	errorPart = regexp.MustCompile(`^(?:` + strings.Join([]string{
		`(?:(?:cannot|can't|could not|couldn't|failed to|unable to) )?(?:open|stat|lstat|read|write|mkdir|create|remove|unlink|rename|readlink|chdir|chmod|access|exec|fork/exec|load|find)(?: file)?(?: ` + somePath + `)?`,
		somePath,
		`(?i:get|head|post|put|patch|delete) "https?://[^\s"@]*"`,
		`dial (?:tcp|udp|unix)[46]?(?: [\w.:/\[\]%-]+)?`, `lookup [\w.-]+(?: on [\w.:\[\]-]+)?`,
		`(?:proxy)?connect(?: tcp)?`, `(?:read|write) (?:tcp|udp)[46]? [\d.:\[\]a-f>-]+`, `tls|x509|ssl`,
		`[A-Z][A-Za-z]*(?:Error|Exception)`, `exit status \d+`,
	}, "|") + `)$`)
	quotedName = regexp.MustCompile(`^["'][\w./+-]+["']$`)
	// Names that people give programs and settings, and never a value with
	// digits in it, but for a few well-known programs.
	someName = regexp.MustCompile(`^(?:[a-z][a-z_.+-]*|(?:python|pip)[23](?:\.\d+)?|[A-Z][A-Z_]*)$`)
	jsonWord = regexp.MustCompile(`^(?:null|true|false|None|True|False)\s*(?:[,}\]]|$)`)
	number   = regexp.MustCompile(`^-?[\d.]+\s*[,}\]]`)
)

// A path with at least one more slash in it, or that starts with a dot.
const somePath = `['"]?(?:/[\w.@-]+(?:/[\w.@-]+)+|\.{1,2}/[\w./@-]+)['"]?`

const hiddenLine = "[a line that looks like it holds a secret is hidden]"

// Words of ordinary error messages. "API_TOKEN: parameter not set" and
// "get-token: command not found" hold no secret, and the answer needs them.
var messageWords = wordSet(`a an and any are argument arguments as at authority bad be been binary busy by can can't cannot certificate command connection context could
	couldn't deadline denied device did didn't directory do does doesn't don't empty end environment eof errno error exceeded executable exec exist exists expected
	expired failed file files for format found given handshake has have host if in incorrect input instead invalid is isn't it library line long loop malformed
	many may misbehaving mismatch must name need needed needs network no not null of on only open operation option or out parameter path $path permission
	permitted please program provide provided read readonly read-only refused required requires rejected resource revoked route server set
	short should signed such symbolic system temporarily text the this timed to too unable unavailable unbound undefined unexpected unreachable unset unauthorized
	unknown use used valid value variable was wasn't when with write wrong you your`)

// One word that says there is no secret here.
var notSecret = wordSet(`true false yes no on off null none nil 0 1 empty missing required invalid expired unset undefined unauthorized denied`)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// plainWords counts the words of s that error messages use, or returns 0 if it
// has any other word.
func plainWords(s string) int {
	known, before := 0, ""
	for _, w := range strings.Fields(strings.ToLower(s)) {
		w = strings.Trim(w, "[]().,;:!?'\"`‘’")
		switch {
		case messageWords[w] || notSecret[w] || w == "i/o":
			known++
		case len(w) > 3 || strings.Trim(w, "0123456789") != "" || (before != "errno" && before != "line"):
			return 0
		}
		before = w
	}
	return known
}

// isMessage says if text after a name is an error about it, not its value.
// inName is set when the name is the end of a longer one, like get-token.
func isMessage(s string, inName bool) bool {
	if len(s) > longestLine {
		return false
	}
	s = strings.ReplaceAll(s, `\"`, `"`) // errors get quoted again in logs
	if aboutName.MatchString(s) {
		return true
	}
	if !strings.Contains(s, " ") {
		return notSecret[strings.ToLower(strings.Trim(s, "[]().,;:!?'\"`‘’"))]
	}
	// Which errors can be about the name of a program or a variable.
	named := nothing
	if inName {
		named = missingProgram
	}
	if n := numbered.FindString(s); n != "" {
		s, named = s[len(n):], shellSays
		if bashOnly.MatchString(s) || strings.HasPrefix(s, "Syntax error: ") {
			return true
		}
	}
	parts := strings.Split(s, ": ")
	last := parts[len(parts)-1]
	if len(parts) > 1 && plainWords(last) < 2 {
		if before := parts[len(parts)-2]; aPath.MatchString(last) || (named.MatchString(before) && someName.MatchString(last)) {
			parts = parts[:len(parts)-1] // "command not found: jq", as zsh says it
			last = before
		}
	}
	if n := plainWords(last); n == 0 || (n == 1 && len(parts) == 1) {
		return false
	}
	for i, p := range parts[:len(parts)-1] {
		afterExec := i > 0 && strings.HasSuffix(parts[i-1], "exec")
		if !errorPart.MatchString(p) && plainWords(p) == 0 && !(named.MatchString(last) && someName.MatchString(p)) && !(afterExec && quotedName.MatchString(p)) {
			return false
		}
	}
	return true
}

var (
	aPath          = regexp.MustCompile("^" + somePath + "$")
	nothing        = regexp.MustCompile(`^$`)
	missingProgram = regexp.MustCompile(`(?i)^(?:command not found|no such file or directory)$`)
	shellSays      = regexp.MustCompile(`(?i)^(?:(?:command )?not found|no such file or directory|permission denied|is a directory|` +
		`parameter (?:null or )?not set|unbound variable)$`)
)

// span is where a secret stands in a line. many means it can be several
// values, as in a cookie.
type span struct {
	from, to int
	many     bool
}

// secretSpans finds the secrets that a line gives a name, like "password=x".
func secretSpans(l string) []span {
	var out []span
	for pos := 0; pos < len(l); {
		m := secretField.FindStringSubmatchIndex(l[pos:])
		if m == nil {
			break
		}
		group := 2
		if m[2] < 0 {
			group = 6
		}
		name := strings.ToLower(l[pos+m[group] : pos+m[group+1]])
		sep := strings.TrimSpace(l[pos+m[group+2] : pos+m[group+3]])
		start := pos + m[1]
		pos = start
		if to := valueEnd(l, start, name, sep); to > start {
			// Go on inside it: what looks like the value can be another name,
			// with a value that ends later.
			out = append(out, span{start, to, strings.HasPrefix(name, "auth") || strings.HasPrefix(name, "cookie")})
			if to >= len(strings.TrimRight(l, blanks)) {
				break // nothing is left to hide
			}
		}
	}
	for pos := 0; pos < len(l); {
		m := secretOption.FindStringIndex(l[pos:])
		if m == nil {
			break
		}
		start := pos + m[1]
		pos = start
		value := l[start:lineEnd(l, start)]
		if rest, ok := strings.CutPrefix(value, "[hidden]"); ok && endsWord(rest) {
			continue // done before
		}
		to := quotedEnd(value)
		if to == 0 {
			to = wordEnd(value)
			w := strings.ToLower(strings.Trim(value[:to], ".,;:!?)]'\""))
			if w == "" || messageWords[w] || notSecret[w] || strings.ContainsRune("-|&;<>", rune(value[0])) {
				continue
			}
		}
		out = append(out, span{start, start + to, false})
		pos = start + to
	}
	for _, m := range basicAuth.FindAllStringSubmatchIndex(l, -1) {
		text := strings.NewReplacer("-", "+", "_", "/", "=", "").Replace(l[m[2]:m[3]])
		if b, err := base64.RawStdEncoding.DecodeString(text); err == nil && bytes.Contains(b, []byte(":")) {
			out = append(out, span{m[2], m[3], false})
		}
	}
	return out
}

// valueEnd finds the end of the value that starts at start, or returns 0 if it
// is not a secret. When in doubt it takes more: half a secret is still a leak,
// and GitHub cannot mask it any more.
func valueEnd(l string, start int, name, sep string) int {
	value := l[start:lineEnd(l, start)]
	if rest, ok := strings.CutPrefix(value, "[hidden]"); ok && endsWord(rest) {
		return 0 // done before
	}
	// token::parse is code, but "::set-output name=token::abc" holds a token.
	code := strings.HasSuffix(sep, ":") && !strings.HasPrefix(strings.TrimSpace(l), "::")
	if value == "" || (code && value[0] == ':') {
		return 0
	}
	inName := partOfName(l[:start], name)
	if n := quotedEnd(value); n > 0 {
		if strings.Trim(value[:n], `\"'`) == "" {
			return 0
		}
		// In "bad token: 'x': 'y'" it is a name, and what follows is the value.
		if after := strings.TrimLeft(value[n:], " \t"); after != "" && strings.IndexByte(":=", after[0]) >= 0 {
			if after = strings.TrimLeft(after, ":=> \t"); after != "" && !isMessage(after, false) {
				return start + len(value)
			}
		}
		return start + n
	}
	if strings.HasSuffix(sep, ":") {
		if jsonWord.MatchString(value) {
			return 0
		}
		if n := number.FindString(value); n != "" && len(sep) > 1 { // "pin": 1234, "x": ...
			return start + len(strings.TrimRight(n, " \t,}]"))
		}
		if inPathList(l[:start], sep, value) {
			return 0
		}
	}
	if strings.HasSuffix(name, "pwd") && value[0] == '/' {
		return 0 // the current folder
	}
	n := len(value)
	if !strings.HasSuffix(sep, ":") && !strings.HasPrefix(name, "auth") {
		n = wordEnd(value)
		inURL := strings.LastIndexAny(l[:start], "?&") > strings.LastIndexAny(l[:start], " \t\"'")
		if spaces := strings.Contains(name, "pass") || strings.Contains(name, "secret") || strings.Contains(name, "cookie") || name == "pwd"; spaces && !inURL {
			for n < len(value) {
				rest := strings.TrimLeft(value[n:], blanks)
				if nextField.MatchString(rest) {
					break
				}
				n = len(value) - len(rest) + wordEnd(rest)
			}
		}
		if notSecret[strings.ToLower(strings.Trim(value[:n], "().,;:!?"))] {
			return 0
		}
	} else if isMessage(value, inName) {
		return 0
	}
	return start + n
}

// partOfName says if name, the last one in s, is the end of a program's name,
// like get-token or ./token, and not of a header like X-Auth-Token.
func partOfName(s, name string) bool {
	i := strings.LastIndex(strings.ToLower(s), name)
	if i < 1 || strings.IndexByte("-_/.", s[i-1]) < 0 || strings.HasPrefix(name, "auth") || strings.HasPrefix(name, "cookie") {
		return false
	}
	word := strings.ToLower(s[strings.LastIndexAny(s[:i], " \t\"'")+1 : i])
	return !strings.HasPrefix(word, "x-") && word == s[i-len(word):i]
}

// inPathList says if a colon only separates folders, as in PATH=/opt/token:/bin.
func inPathList(before, sep, value string) bool {
	folder := strings.TrimSuffix(before[strings.LastIndexAny(before[:len(before)-1], ": \t=,\"'")+1:], ":")
	return sep == ":" && before[len(before)-1] == ':' && strings.HasPrefix(folder, "/") && knownFolder.MatchString(value)
}

// A secret can start with a slash too, so only folders that everyone has count.
var knownFolder = regexp.MustCompile(`^(?:~/|\$HOME\b|/(?:app|bin|data|etc|home|lib(?:64)?|mnt|nix|opt|private|proc|root|run|sbin|srv|tmp|usr|var|Applications|Library|System|Users|Volumes)(?:[/:\s]|$))`)

// lineEnd is where the text around start ends: at the quote that was open
// there, as in -H 'Cookie: x', or at the end of the line.
func lineEnd(l string, start int) int {
	var open byte
	for i := 0; i < start; i++ {
		switch c := l[i]; {
		case c == '\\':
			i++
		case open != 0:
			if c == open {
				open = 0
			}
		case (c == '"' || c == '\'') && (i == 0 || strings.IndexByte(" \t=([{,:;$", l[i-1]) >= 0):
			open = c
		}
	}
	end := max(start, len(strings.TrimRight(l, " \t\r")))
	for i := start; open != 0 && i < end; i++ {
		if l[i] == '\\' {
			i++
		} else if l[i] == open && endsWord(l[i+1:]) {
			return i
		}
	}
	return end
}

// quotedEnd is the length of the quoted text that s starts with, or 0.
func quotedEnd(s string) int {
	n := len(s) - len(strings.TrimLeft(s, `\`))
	if n == len(s) || (s[n] != '"' && s[n] != '\'') {
		return 0
	}
	quote := s[:n+1] // it can be \" when it is inside other quotes
	for i := len(quote); i < len(s); i++ {
		if strings.HasPrefix(s[i:], quote) {
			i += len(quote)
			if !endsWord(s[i:]) {
				i += wordEnd(s[i:])
			}
			return i
		}
		if s[i] == '\\' {
			i++
		}
	}
	return len(s)
}

func endsWord(s string) bool {
	return s == "" || strings.IndexByte(" \t\r,;)}]&|:<>\"'`\\", s[0]) >= 0
}

const blanks = " \t\r\n\f\v"

func wordEnd(s string) int {
	if i := strings.IndexAny(s, blanks); i >= 0 {
		return i
	}
	return len(s)
}

// Variables that hold a list of folders. A folder can have a name like token.
var pathList = regexp.MustCompile(`(?i)(path|dirs)$`)

var oneFolder = regexp.MustCompile(`^(?:[^:\n]*[/.~$][^:\n]*|[A-Za-z_-]*)$`)

func foldersOnly(value string) bool {
	for _, d := range strings.Split(value, ":") {
		if strings.HasPrefix(d, " ") || !oneFolder.MatchString(d) {
			return false
		}
	}
	return strings.Contains(value, "/")
}

func isSecret(name, value string) bool {
	if secretName.MatchString(name) || secretValue.MatchString(value) {
		return true
	}
	if pathList.MatchString(name) && foldersOnly(value) {
		value = strings.ReplaceAll(value, ":", "\n") // look at each folder by itself
	}
	return len(secretsIn(value)) > 0
}

// secretsIn returns the secrets inside a longer text, without the rest of it.
func secretsIn(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		for _, s := range secretSpans(l) {
			v := strings.Trim(l[s.from:s.to], "\\\"' \t\r")
			out = append(out, v)
			if s.many {
				for _, w := range strings.FieldsFunc(v, func(r rune) bool { return strings.ContainsRune(" \t;,=\"'", r) }) {
					if len(w) >= 8 {
						out = append(out, w)
					}
				}
			} else if i := strings.IndexAny(v, " \t;&,\"'"); i > 0 {
				out = append(out, v[:i])
			}
		}
		for _, m := range secretValue.FindAllString(l, -1) {
			if login, ok := strings.CutPrefix(m, "://"); ok {
				login = strings.TrimSuffix(login, "@")
				if _, password, ok := strings.Cut(login, ":"); ok {
					login = password
				}
				out = append(out, login)
			} else if f := strings.Fields(m); len(f) == 2 && strings.EqualFold(f[0], "bearer") {
				out = append(out, f[1])
			}
		}
	}
	return out
}

// secretsOf returns every text that must not be shown, because one of these
// sets of variables holds it as a secret.
func secretsOf(envs ...map[string]string) []string {
	var out []string
	for _, env := range envs {
		for k, v := range env {
			if v != hiddenValue && isSecret(k, v) {
				out = append(append(out, strings.Split(v, "\n")...), secretsIn(v)...)
			}
		}
	}
	return out
}

var unusualText = regexp.MustCompile(`[0-9]|[a-z][A-Z]|[^\w./:,-]`)

// looksRandom tells a real secret from a word like "production", which other
// variables can hold too.
func looksRandom(v string) bool {
	return len(v) >= 8 && unusualText.MatchString(v) && !strings.HasPrefix(v, "/")
}

// secretVars names the variables that hold a secret or a copy of one.
func secretVars(envs ...map[string]string) map[string]bool {
	var values []string
	for _, v := range secretsOf(envs...) {
		if v = strings.TrimSpace(v); looksRandom(v) {
			values = append(values, v)
		}
	}
	out := map[string]bool{}
	for _, env := range envs {
		for k, v := range env {
			hide := isSecret(k, v)
			for _, s := range values {
				hide = hide || (k != "PATH" && k != "HOME" && strings.Contains(v, s))
			}
			if hide {
				out[k] = true
			}
		}
	}
	return out
}

// redact takes out secret-looking variables, others that hold a copy of one,
// and secrets in the saved error text.
func (s *Snapshot) redact() {
	s.Redacted = nil
	s.Context = s.Context.clone()
	s.Stderr = hideSecrets(s.Stderr, s.Context.Env)
	for k := range secretVars(s.Context.Env) {
		s.Redacted = append(s.Redacted, k)
		delete(s.Context.Env, k)
	}
	sort.Strings(s.Redacted)
}

// Color codes, titles and other instructions to a terminal. A title that is
// never finished ends with its line.
var ansi = regexp.MustCompile("(?:\x1b\\[|\u009b)[0-?]*[ -/]*[@-~]|\x1b[\\]PX^_][^\x07\x1b\r\n]*(?:\x07|\x1b\\\\)?|\x1b[ -/]*[0-~]")

// hideSecrets makes a command's output safe to save or show again. envs are
// the variables the command had.
func hideSecrets(output string, envs ...map[string]string) string {
	return hideText(output, secretsOf(envs...))
}

// hideText hides these texts, and anything else that looks like a secret.
func hideText(output string, texts []string) string {
	// A color in the middle of a secret must not keep it from being found.
	output = ansi.ReplaceAllString(output, "")
	var values []string
	for _, v := range texts {
		if v = strings.TrimSpace(ansi.ReplaceAllString(v, "")); len(v) < 4 {
			continue
		}
		values = append(values, v)
		if !utf8.ValidString(v) { // saved output has these in place of odd bytes
			values = append(values, strings.ToValidUTF8(v, "?"), string([]rune(v)))
		}
	}
	// Longest first, so one secret inside another does not leave the rest.
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })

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
		spans := secretSpans(l)
		for _, v := range values {
			spans = append(spans, wordsWith(l, v)...)
		}
		out = append(out, cutSpans(l, spans))
	}
	return strings.Join(out, "\n")
}

// wordsWith finds a secret, and the whole word around it. It can be part of a
// longer one that GitHub would mask, but only if all of it is there.
func wordsWith(l, secret string) []span {
	var out []span
	for pos := 0; ; {
		i := strings.Index(l[pos:], secret)
		if i < 0 {
			return out
		}
		from, to := pos+i, pos+i+len(secret)
		from = strings.LastIndexAny(l[:from], " \t\r\f\v") + 1
		to += wordEnd(l[to:])
		out = append(out, span{from, to, false})
		pos = to
	}
}

func cutSpans(l string, spans []span) string {
	if len(spans) == 0 {
		return l
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	var b strings.Builder
	end := 0
	for i, s := range spans {
		if i == 0 || s.from > end {
			b.WriteString(l[end:s.from] + "[hidden]")
		}
		end = max(end, s.to)
	}
	return b.String() + l[end:]
}
