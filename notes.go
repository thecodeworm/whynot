package main

import (
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
)

// asksQuestion reports whether output stops at something like "Continue? [y/N] ".
var question = regexp.MustCompile(`(?i)([?:>\])]|password|passphrase|continue)\s*$`)

func asksQuestion(output string) bool {
	line := lastPrompt(output)
	return line != "" && question.MatchString(line)
}

// lastPrompt is the unfinished last line, where a waiting command leaves its question.
func lastPrompt(output string) string {
	output = strings.ReplaceAll(output, "\r", "\n")
	return strings.TrimSpace(output[strings.LastIndexByte(output, '\n')+1:])
}

var bashOnly = regexp.MustCompile(`\[\[: (?:command )?not found|unexpected operator|Syntax error: "\(" unexpected|syntax error: unexpected "\("|syntax error near unexpected token ` + "`" + `\('|Bad substitution|bad substitution|(?:source|declare|shopt|pushd): (?:command )?not found|Syntax error: redirection unexpected`)

// Tools that add folders to PATH from a shell startup file.
var managers = []struct{ part, name string }{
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

// Files that interactive shells read and cron, CI and ssh commands do not.
var startupFiles = []string{".bashrc", ".zshrc", ".bash_profile", ".bash_login", ".profile", ".zprofile", ".config/fish/config.fish"}

// setIn finds the startup file line that matches. It only ever returns the
// place, never the text, which could hold a secret.
func setIn(home string, match func(line string) bool) string {
	for _, f := range startupFiles {
		r, err := openRegular(filepath.Join(home, f))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(r)
		r.Close()
		for i, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); !strings.HasPrefix(line, "#") && match(line) {
				return fmt.Sprintf("~/%s line %d", f, i+1)
			}
		}
	}
	return ""
}

func whereSet(f Factor, home string) string {
	if f.Name != "PATH" {
		re := regexp.MustCompile(`(^|[\s;])(export\s+|set\s+-\w+\s+)?` + regexp.QuoteMeta(f.Name) + `(=|\s)`)
		return setIn(home, re.MatchString)
	}
	for _, d := range f.Add {
		short := strings.TrimPrefix(d, home)
		found := setIn(home, func(l string) bool {
			if strings.Contains(l, d) || (short != d && len(short) > 1 && strings.Contains(l, short)) {
				return true
			}
			m := manager(d)
			return m != "" && m != "Go" && strings.Contains(strings.ToLower(l), strings.ToLower(m))
		})
		if found != "" {
			return found
		}
	}
	return ""
}

// notes explains where a cause usually comes from.
func notes(causes []Factor, failure Result, fixed Context, local bool) []string {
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
			if at := whereSet(f, fixed.Env["HOME"]); at != "" {
				out = append(out, fmt.Sprintf("%s comes from %s. Only a terminal loads that file.", f.Name, at))
			}
		}
		for _, d := range f.Add {
			switch m := manager(d); m {
			case "", "Homebrew", "Go", "Rust":
			default:
				if strings.ContainsAny(d, "0123456789") && !strings.HasSuffix(d, "/shims") {
					out = append(out, fmt.Sprintf("That folder belongs to one version from %s. Update the path when you change version.", m))
				}
			}
		}
	}
	return out
}

// errorClue explains errors that mean the same wherever they happen.
func errorClue(output string) string {
	for _, f := range []func(string) string{windowsClue, sudoClue, optionClue} {
		if s := f(output); s != "" {
			return s
		}
	}
	return ""
}

// clue reads an error message for a likely cause when nothing could be proven.
func clue(output string) string {
	if bashOnly.MatchString(output) {
		return "that error is what sh says about bash syntax. Try #!/bin/bash as the first line of the script."
	}
	if m := nodeSpawn.FindStringSubmatch(output); m != nil {
		return fmt.Sprintf("`%s` could not be started: Node's ENOENT can mean the program is missing or its working folder does not exist.", m[1])
	}
	for _, re := range notFound {
		if m := re.FindStringSubmatch(output); m != nil {
			return fmt.Sprintf("`%s` is not installed there, or its folder is not in PATH.", m[1])
		}
	}
	return ""
}

// noShebang reports whether a program is a text script with no #! line.
func noShebang(c Context) (string, bool) {
	if c.Script != "" || len(c.Argv) == 0 {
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
