package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// What a question that waits for an answer looks like, such as "Continue? [y/N] ".
// Brackets or a colon at the end are not enough: progress bars have them too.
var question = regexp.MustCompile(`(?i)` + strings.Join([]string{
	`\?\s*([\[(][^\])]*[\])])?\s*:?$`, // Overwrite? [y/N]:
	`[\[(]\s*(y|yes)\s*[/|]\s*(n|no)\b[^\])]*[\])]\s*[:?>]?$`,
	`\b(password|passphrase|passcode|username|login|pin|choice|selection|answer)\b.*:\s*([\[(][^\])]*[\])]:?)?$`,
	`^(password|passphrase)$`,
	`^(please )?enter\b`,
	`^(please )?(choose|select|pick|type .* to)\b.*[:>\])]$`,
	`\b(press|hit)\W*(the )?\W*(any key|a key|enter|return|space)\b`,
	`\b(continue|proceed)$`,
	`^[\w.-]*>{1,3}$`, // mysql>
}, "|"))

// asksQuestion reports whether output stops at a question.
func asksQuestion(output string) bool {
	line := lastPrompt(output)
	return line != "" && question.MatchString(line)
}

// lastPrompt is the unfinished last line, where a waiting command leaves its question.
func lastPrompt(output string) string {
	output = strings.ReplaceAll(ansi.ReplaceAllString(output, ""), "\r", "\n")
	return strings.TrimSpace(output[strings.LastIndexByte(output, '\n')+1:])
}

var (
	bashOnly = regexp.MustCompile(strings.Join([]string{
		`\[\[: (?:command )?not found`, `unexpected operator`, `Syntax error: "\(" unexpected`, `syntax error: unexpected "\("`,
		`Bad substitution`, `Syntax error: redirection unexpected`,
		`(?m)(?:^|[\s:])(?:source|declare|typeset|let|shopt|pushd|popd|mapfile|readarray): (?:command )?not found`,
		`\bread: (?:line \d+: )?[Ii]llegal option -[as]\b`, `\bwait: (?:line \d+: )?[Ii]llegal option -n\b`,
		`\bset: (?:line \d+: )?[Ii]llegal option -o pipefail\b`, `Syntax error: Bad for loop variable`,
		`(?:^|[\s:])(?:exec: -a|disown|compgen|coproc|[A-Za-z_]\w*\+=\S*): (?:command )?not found`,
		bashToo,
	}, "|"))
	// bash itself can say these too, about a real mistake.
	bashMayMean = regexp.MustCompile(bashToo)
)

const bashToo = "syntax error near unexpected token `\\('|bad substitution"

// failing is what whynot knows about the run that an error comes from.
type failing struct {
	c    Context
	code int
	path string // the script it runs, or "" when there is none or it is not known
	text string
}

func newFailing(c Context, code int) failing {
	f := failing{c: c, code: code}
	if c.Script != "" {
		f.text = c.Script
	} else if p := scriptPath(c); p != "" {
		if f.text = scriptText(p); f.text != "" {
			f.path = p
		}
	}
	return f
}

var changesFolder = regexp.MustCompile(`(?m)(?:^|[\s;&|({])(?:cd|pushd|popd|chdir)\b|\bchdir\(`)

// cwd is the folder that relative paths in the errors start from, or "" when the
// script can have gone somewhere else first.
func (f failing) cwd() string {
	if changesFolder.MatchString(f.text) {
		return ""
	}
	return f.c.Cwd
}

// interpreter is the program that a #! line names, without its folder.
func interpreter(text string) string {
	first, _, _ := strings.Cut(text, "\n")
	if !strings.HasPrefix(first, "#!") {
		return ""
	}
	// It is the last word, except for options.
	words := strings.Fields(first[2:])
	for len(words) > 1 && strings.HasPrefix(words[len(words)-1], "-") {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		return ""
	}
	return filepath.Base(words[len(words)-1])
}

// bashClue explains what sh says about bash syntax.
func bashClue(output string, f failing) string {
	if !bashOnly.MatchString(output) {
		return ""
	}
	// Without the words that only sh uses, bash may be right about a mistake.
	unsure := !bashOnly.MatchString(bashMayMean.ReplaceAllString(output, ""))
	said := "that error is what `sh` says about bash syntax. "
	if unsure {
		said = "that error often means that `sh` ran bash syntax. "
	}
	// What runs the code, or "" when that is not known.
	runner, byName := "", ""
	switch {
	case f.c.Script != "":
		runner = filepath.Base(f.c.argv()[0])
	case f.path != "" && has(shells, filepath.Base(f.c.Argv[0])): // sh job.sh
		byName = filepath.Base(f.c.Argv[0])
		runner = byName
	case f.path != "":
		if runner = interpreter(f.text); runner == "" {
			runner = filepath.Base(f.c.plainScriptShell())
		}
	}
	switch {
	case has([]string{"bash", "zsh", "ksh"}, runner):
		if unsure {
			return ""
		}
		return said + fmt.Sprintf("This is run with `%s`, so look for something in it that runs `sh`.", runner)
	case f.c.Script != "":
		return said + "Put the code in a script that starts with `#!/bin/bash`, or run it as `bash -c '...'`."
	case byName != "":
		return said + fmt.Sprintf("`%s` ignores the first line of a script it is given, so run it with `bash` instead.", byName)
	case has(shells, runner):
		return said + "Try `#!/bin/bash` as the first line of the script."
	case runner != "":
		return said + "Something in the script runs `sh`. Use `bash` there."
	}
	return said + "Try `#!/bin/bash` as the first line of the script. If it is there already, something runs the script as `sh script`, which ignores that line."
}

// Tools that add folders to PATH from a shell startup file.
var managers = []struct{ part, name string }{
	{"/.bun/", "Bun"}, {"/.deno/", "Deno"},
	{"/miniconda3/envs/", "conda"}, {"/anaconda3/envs/", "conda"}, {"/.conda/envs/", "conda"},
	{"/.nvm/", "nvm"}, {"/.pyenv/", "pyenv"}, {"/.rbenv/", "rbenv"}, {"/.asdf/", "asdf"},
	{"/.volta/", "volta"}, {"/mise/", "mise"}, {"/fnm", "fnm"}, {"/.sdkman/", "SDKMAN"},
	{"/.cargo/", "Rust"}, {"/usr/local/go/", "Go"}, {"/homebrew/", "Homebrew"}, {"/linuxbrew/", "Homebrew"},
}

func manager(dir string) string {
	for _, m := range managers {
		if strings.Contains(dir+"/", m.part) {
			return m.name
		}
	}
	return ""
}

// startupFiles lists the user startup files for this shell, in order.
// bash and sh read only the first one of a few that they find.
func startupFiles(shell, home string) []string {
	switch filepath.Base(shell) {
	case "bash":
		for _, f := range []string{".bash_profile", ".bash_login", ".profile"} {
			if _, err := os.Stat(filepath.Join(home, f)); err == nil {
				return []string{f, ".bashrc"}
			}
		}
		return []string{".bashrc"}
	case "zsh":
		return []string{".zshenv", ".zprofile", ".zshrc", ".zlogin"}
	case "fish":
		const dir = ".config/fish/conf.d"
		var files []string
		entries, _ := os.ReadDir(filepath.Join(home, dir)) // ReadDir sorts by name.
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".fish") {
				files = append(files, filepath.Join(dir, entry.Name()))
			}
		}
		return append(files, ".config/fish/config.fish")
	case "sh", "dash", "ash", "ksh":
		return []string{".profile"}
	}
	return nil
}

var (
	// Text in which NAME=value sets nothing for the shell itself.
	inside     = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'|\$\([^()]*\)|` + "`[^`]*`")
	startsFunc = regexp.MustCompile(`^\s*(?:function\s+[\w-]+|[\w-]+\s*\(\))`)
	quotedAll  = regexp.MustCompile(`^(?:"([^"\\$` + "`" + `]*)"|'([^']*)'|([^\s"'\\$` + "`" + `;&|()~*?{]*))(?:\s*(?:[;&#].*)?)$`)
)

// startupLines returns the lines of a startup file that run when a terminal
// opens, and "" for the others. A function runs later, if at all.
func startupLines(path string) []string {
	r, err := openRegular(path)
	if err != nil {
		return nil
	}
	defer r.Close()
	b, _ := io.ReadAll(io.LimitReader(r, 1<<20))
	lines := strings.Split(string(b), "\n")
	inFunc := false
	for i, l := range lines {
		starts := startsFunc.MatchString(l)
		if starts || inFunc {
			inFunc = !strings.HasPrefix(l, "}") && !(starts && strings.Contains(l, "}"))
			lines[i] = ""
			continue
		}
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "#") {
			l = ""
		}
		lines[i] = l
	}
	return lines
}

// setsVariable finds the line that gives a variable this value. It returns 0
// when there is none, and -1 when it is not clear.
func setsVariable(lines []string, name string, value *string) int {
	n := regexp.QuoteMeta(name)
	start := `(?:^|[;&|{]|\bthen|\bdo|\belse)\s*`
	exported := regexp.MustCompile(start + `(?:export|declare\s+-\w*x\w*|typeset\s+-\w*x\w*|set\s+(?:-\w*x\w*|--export|-\w+\s+-x))\s+(?:[^;&|]*\s)?` + n + `(?:[=\s;&|]|$)`)
	plain := regexp.MustCompile(start + n + `=[^\s;&|]*\s*(?:$|[;&|#])`)
	unset := regexp.MustCompile(start + `(?:unset|set\s+-\w*e\w*)\s+(?:[^;&|]*\s)?` + n + `(?:[\s;&|]|$)`)
	assigned := regexp.MustCompile(`(?:^|\s|;)` + n + `(?:=|\s+)(.*)$`)
	last, isExported := 0, false
	for i, l := range lines {
		bare := inside.ReplaceAllString(l, "Q")
		switch {
		case unset.MatchString(bare):
			last, isExported = 0, false
		case exported.MatchString(bare):
			isExported = true
			if last == 0 || !strings.HasSuffix(strings.TrimRight(bare, " \t;"), name) { // "export NAME" gives no value
				last = i + 1
			}
		case plain.MatchString(bare):
			last = i + 1
		}
	}
	if last == 0 || !isExported {
		return 0
	}
	// When the line gives the value in plain text, it has to be the same one.
	if m := assigned.FindStringSubmatch(lines[last-1]); m != nil && value != nil && *value != hiddenValue {
		if q := quotedAll.FindStringSubmatch(m[1]); q != nil && q[1]+q[2]+q[3] != *value {
			return -1
		}
	}
	return last
}

// addsFolder finds the line that puts a folder in PATH.
func addsFolder(lines []string, dir, home string) int {
	names := regexp.QuoteMeta(dir)
	if short, ok := strings.CutPrefix(dir, home+"/"); ok && home != "/" {
		names += `|(?:~|\$HOME|\$\{HOME\})/` + regexp.QuoteMeta(short)
	}
	listed := regexp.MustCompile(`(?i)path.*(?:^|[^\w./-])(?:` + names + `)/?(?:$|[^\w./-])`)
	evaluated := regexp.MustCompile(`(?:\beval\b|\bsource\b|^\.\s).*(?:^|[^\w./-])(?:` + names + `)/`)
	loads := regexp.MustCompile(`(?i)^(?:export|eval|source|\.|\[|if|set|test)\b|^[.\[]|path|\|\s*source`)
	m := manager(dir)
	for i, l := range lines {
		if m == "conda" && strings.TrimSpace(l) == "conda activate "+filepath.Base(filepath.Dir(dir)) {
			return i + 1
		}
		if listed.MatchString(l) || evaluated.MatchString(l) {
			return i + 1
		}
		if m != "" && m != "Go" && loads.MatchString(l) && strings.Contains(strings.ToLower(l), strings.ToLower(m)) {
			return i + 1
		}
	}
	return 0
}

var plainStartupPath = regexp.MustCompile(`^[A-Za-z0-9_./ -]+$`)

// whereSet finds the line in a startup file that a cause comes from. It says
// nothing when that is not clear, and only ever returns the place, never the
// text, which could hold a secret.
func whereSet(f Factor, good Context) string {
	home := good.Env["HOME"]
	if home == "" {
		return ""
	}
	shell := good.Env["SHELL"]
	zdotdir := good.Env["ZDOTDIR"]
	if filepath.Base(shell) == "zsh" && zdotdir != "" && (!filepath.IsAbs(zdotdir) || !plainStartupPath.MatchString(zdotdir)) {
		return ""
	}
	var paths []string
	for _, name := range startupFiles(shell, home) {
		dir := home
		if filepath.Base(shell) == "zsh" && zdotdir != "" {
			if name == ".zshenv" {
				// ZDOTDIR may be inherited or set in ~/.zshenv.
				paths = append(paths, filepath.Join(home, name))
				if filepath.Clean(zdotdir) != filepath.Clean(home) {
					paths = append(paths, filepath.Join(zdotdir, name))
				}
				continue
			}
			dir = zdotdir
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	found := ""
	for _, path := range paths {
		lines := startupLines(path)
		line := 0
		if f.Name == "PATH" {
			for _, d := range f.Add {
				if d == "" { // the current folder
					continue
				}
				if line = addsFolder(lines, d, home); line > 0 {
					break
				}
			}
		} else {
			line = setsVariable(lines, f.Name, f.Good)
		}
		switch {
		case line < 0 || (line > 0 && found != "" && f.Name != "PATH"):
			return "" // two files set it, or one that has another value
		case line > 0 && found == "":
			shown := filepath.ToSlash(path)
			if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				shown = "~/" + filepath.ToSlash(rel)
			}
			if !plainStartupPath.MatchString(strings.TrimPrefix(shown, "~/")) || isSecret("", shown) {
				return ""
			}
			found = fmt.Sprintf("%s line %d", shown, line)
		}
	}
	return found
}

// notes explains where a cause usually comes from.
func notes(causes []Factor, failure Result, good Context, place string, local bool) []string {
	var out []string
	for _, f := range causes {
		if f.Kind != "env" || f.Good == nil {
			continue
		}
		if f.Name == "SHELL" {
			if bashOnly.MatchString(failure.Output) {
				out = append(out, "This is bash syntax, but sh ran it.")
			}
			continue
		}
		if local {
			if at := whereSet(f, good); at != "" {
				why := "Only a terminal loads that file."
				if place == "sudo" {
					why = "sudo removes most environment variables and can reset PATH when sudoers sets secure_path."
				} else if filepath.Base(good.Env["SHELL"]) == "fish" {
					why = "Fish reads that file at startup, even without a terminal."
				} else if place == "ssh" {
					why = "A command over ssh does not get that far."
				} else if strings.Contains(at, ".zshenv") {
					why = "Only zsh loads that file."
				}
				out = append(out, fmt.Sprintf("%s comes from %s. %s", f.Name, at, why))
			}
		}
		for _, d := range f.Add {
			if m := versionedBy(d); m != "" {
				out = append(out, fmt.Sprintf("That folder belongs to one version from %s. Update the path when you change version.", m))
			}
		}
		// Check for PATH folders with literal $HOME, ${HOME}, $PATH, or ~
		// These appear in the failing PATH (f.Bad), not in f.Add (which are missing folders)
		if f.Name == "PATH" && f.Bad != nil {
			badPath := splitPath(*f.Bad)
			for _, d := range badPath {
				if hasBrokenPathPrefix(d) {
					out = append(out, fmt.Sprintf("PATH holds the text %q, which cron does not replace. Write the full path.", d))
					break
				}
			}
		}
	}
	return out
}

var aVersion = regexp.MustCompile(`/v?\d+(\.\d+)*[\w.+-]*(/|$)|-\d+\.\d+`)

// versionedBy names the tool that keeps one version of a program in this folder.
// Only the part after the tool's own folder counts: a home folder can have
// digits in its name too.
func versionedBy(dir string) string {
	for _, m := range managers {
		if _, rest, ok := strings.Cut(dir+"/", m.part); ok {
			switch m.name {
			case "Homebrew", "Go", "Rust", "Bun", "Deno", "conda":
				return ""
			}
			if strings.HasPrefix(rest, "_multishells/") { // fnm makes one for each terminal
				return ""
			}
			if aVersion.MatchString("/" + rest) {
				return m.name
			}
			return ""
		}
	}
	return ""
}

// hasBrokenPathPrefix checks if a PATH folder has a literal $HOME, ${HOME}, $PATH, or ~ prefix.
// These are not expanded by cron and indicate a configuration problem.
func hasBrokenPathPrefix(dir string) bool {
	return strings.HasPrefix(dir, "$HOME") || strings.HasPrefix(dir, "${HOME}") || strings.HasPrefix(dir, "$PATH") || strings.HasPrefix(dir, "~")
}

var (
	asciiCodec       = regexp.MustCompile(`UnicodeEncodeError: 'ascii' codec\b`)
	setLocaleWarning = regexp.MustCompile(`warning: setlocale: (?:LC_[A-Z]+|LANG): cannot change locale\b`)
)

// localeErrorClue explains Python encoding failures under an ASCII locale.
func localeErrorClue(output string) string {
	if asciiCodec.MatchString(output) {
		return "the locale may be ASCII (such as `C` or `POSIX`), so Python cannot write non-ASCII text. Try `LANG=C.UTF-8` on Linux, or `LANG=en_US.UTF-8` on macOS."
	}
	return ""
}

// localeWarningClue explains setlocale warnings. It is checked last so a
// warning never hides a clue from the real error that follows it.
func localeWarningClue(output string) string {
	if setLocaleWarning.MatchString(output) {
		return "the requested locale is not installed on this machine. Try `LC_ALL=C.UTF-8` or `unset LC_ALL` on Linux, or `LC_ALL=en_US.UTF-8` or `unset LC_ALL` on macOS (changing `LANG` alone leaves an existing `LC_ALL` override in effect), or install that locale."
	}
	return ""
}

// errorClue explains errors that mean the same wherever they happen.
func errorClue(output string) string {
	for _, f := range []func(string) string{windowsClue, sshClue, sudoClue, certClue, localeErrorClue, processorClue, libraryClue, dockerClue, networkClue, screenClue} {
		if s := f(output); s != "" {
			return s
		}
	}
	return ""
}

// textClue reads an error message for a likely cause when nothing could be proven.
func textClue(output string, f failing) string {
	if s := errorClue(output); s != "" {
		return s
	}
	if s := bashClue(output, f); s != "" { // before options: some sh do not know "set -o pipefail"
		return s
	}
	return optionClue(output)
}

// fileClue looks up the files that an error names.
func fileClue(output string, f failing) string {
	if s := shebangClue(output, f.cwd()); s != "" {
		return s
	}
	if s := missingClue(output, f.cwd()); s != "" {
		return s
	}
	return permissionClue(output, f.cwd(), f.code)
}

// clue names a program that is missing.
func clue(output string, f failing) string {
	if m := nodeSpawn.FindStringSubmatch(output); m != nil {
		return fmt.Sprintf("`%s` could not be started: Node's ENOENT can mean the program is missing or its working folder does not exist.", m[1])
	}
	if name := missingProgram(output, f.code, f.c); name != "" {
		return fmt.Sprintf("`%s` is not installed there, or its folder is not in PATH.", name)
	}
	return ""
}

// missingProgram names a program that the output says is not found, if it really
// is missing. Other things can be "not found" too, such as a user or a page.
func missingProgram(output string, code int, c Context) string {
	for _, re := range notFound {
		all := re.FindAllStringSubmatch(output, -1)
		for i := len(all) - 1; i >= 0; i-- {
			name, match := all[i][1], all[i][0]
			sure := code == 127 || strings.Contains(match, "command not found") || strings.Contains(match, "Unknown command") || strings.Contains(match, "executable file not found") || strings.Contains(match, "is not recognized")
			if _, err := lookPath(name, c); sure && err != nil {
				return name
			}
		}
	}
	return ""
}

// noShebang reports whether a program is a text script with no #! line.
func noShebang(c Context) (string, bool) {
	if c.Script != "" || len(c.Argv) == 0 || runtime.GOOS == "windows" { // which does not read that line
		return "", false
	}
	p, err := resolve(c)
	if err != nil {
		return "", false
	}
	f, err := openRegular(p)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b := make([]byte, 256)
	n, _ := f.Read(b)
	head := string(b[:n])
	return p, n > 0 && !strings.HasPrefix(head, "#!") && !strings.Contains(head, "\x00")
}

var setupAction = map[string]string{
	"node": "actions/setup-node", "npm": "actions/setup-node", "npx": "actions/setup-node",
	"python": "actions/setup-python", "python3": "actions/setup-python", "pip": "actions/setup-python", "pip3": "actions/setup-python",
	"go": "actions/setup-go", "java": "actions/setup-java", "mvn": "actions/setup-java",
	"ruby": "ruby/setup-ruby", "bundle": "ruby/setup-ruby", "uv": "astral-sh/setup-uv",
}
