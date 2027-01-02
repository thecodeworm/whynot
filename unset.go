package main

import (
	"fmt"
	"regexp"
)

// unsetMessage finds the variable that a shell says it may not read. bash says
// "unbound variable", and "parameter null or not set" for ${NAME:?}; dash, zsh
// and BusyBox say "parameter not set", with "or null" for the same form.
var unsetMessage = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*): (?:unbound variable|parameter null or not set|parameter not set(?: or null)?)`)

// unsetClue names the variable that a shell says is not set, and says nothing
// when this environment has it with a value: a script can also forget to set
// its own variable, and then the message is about that script, not about the
// environment. The name is printed, never a value.
func unsetClue(output string, env map[string]string) string {
	m := unsetMessage.FindStringSubmatch(output)
	if m == nil {
		return ""
	}
	if v, ok := env[m[1]]; ok && v != "" {
		return ""
	}
	return fmt.Sprintf("`%s` is not set here. In GitHub Actions, a step only gets variables from `env:`, and a secret has to be passed on by name.", m[1])
}
