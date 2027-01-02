package main

import "regexp"

var (
	noScreen = regexp.MustCompile(`(?i)\bcan(?:not|'t) open display\b|\bMissing X server or \$DISPLAY|\bno \$?DISPLAY environment variable\b|\bcouldn't connect to display\b|Gtk-WARNING.*Failed to open display|` +
		// Matplotlib, when the script chooses a backend that opens windows.
		`Cannot load backend '\w+' which requires the '\w+' interactive framework, as 'headless' is currently running`)
	// Only when TERM is empty or not set. A type that is set but not known here
	// is another problem.
	noTerm = regexp.MustCompile(`(?m)\btput: No value for \$TERM\b|\bTERM environment variable not set\b|(?:^|: )'': unknown terminal type|\bError opening terminal: unknown\.`)
)

// screenClue explains a program that needs a screen or a terminal type. Cron
// and CI have neither.
func screenClue(output string) string {
	switch {
	case noScreen.MatchString(output):
		return "the program wants to open a window, and there is no screen that it can use. " +
			"Look for a headless option, or run it with `xvfb-run` on Linux."
	case noTerm.MatchString(output):
		return "`TERM` is not set, so the program does not know what the terminal can do. " +
			"Cron and CI often have no terminal at all. Use colors and `clear` only when there is one: `[ -t 1 ]` tests that."
	}
	return ""
}
