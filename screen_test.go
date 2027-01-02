package main

import (
	"strings"
	"testing"
)

func TestScreenClue(t *testing.T) {
	const screen, term = "wants to open a window", "`TERM` is not set"
	for output, want := range map[string]string{
		"Error: cannot open display: ": screen,
		"Missing X server or $DISPLAY": screen,
		// Chromium 156
		"[2607:2607:1231/083620.098818:ERROR:ui/ozone/platform/x11/ozone_platform_x11.cc:257] Missing X server or $DISPLAY\n[2607:2607:1231/083620.098863:ERROR:ui/aura/env.cc:253] The platform failed to initialize.  Exiting.": screen,
		// Firefox 153
		"Error: no DISPLAY environment variable specified": screen,
		"Error: cannot open display: :99":                  screen,
		// Matplotlib 3.8 and 3.11
		"ImportError: Cannot load backend 'TkAgg' which requires the 'tk' interactive framework, as 'headless' is currently running": screen,
		// Tkinter, xterm, xeyes and zenity
		"_tkinter.TclError: no display name and no $DISPLAY environment variable": screen,
		"_tkinter.TclError: couldn't connect to display \":99\"":                  screen,
		"xterm: Xt error: Can't open display: \nxterm: DISPLAY is not set":        screen,
		"Error: Can't open display: :99":                                          screen,
		"(zenity:2679): Gtk-WARNING **: 08:36:20.201: Failed to open display":     screen,

		"tput: No value for $TERM and no -T specified": term,
		"TERM environment variable not set.":           term,
		// clear and nano, when TERM is empty
		"'': unknown terminal type.":       term,
		"Error opening terminal: unknown.": term,

		// TERM is set, but this machine does not know the type.
		"'nonsense': unknown terminal type.":  "",
		"tput: unknown terminal \"nonsense\"": "",
		"Error opening terminal: nonsense.":   "",
		// About something else.
		"open terminal failed: not a terminal":         "",
		"error: DATABASE environment variable not set": "",
		"could not display the report":                 "",
	} {
		if got := errorClue(output); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", output, got, want)
		}
	}
}

func TestScreenClueSaysWhatToDo(t *testing.T) {
	if got := errorClue("Error: cannot open display: "); !strings.Contains(got, "headless option") || !strings.Contains(got, "`xvfb-run` on Linux") {
		t.Errorf("got %q", got)
	}
	// Setting TERM would put color codes in log files.
	got := errorClue("tput: No value for $TERM and no -T specified")
	if !strings.Contains(got, "only when there is one") || strings.Contains(got, "TERM=") {
		t.Errorf("got %q", got)
	}
}

func TestScreenClueIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	for text, want := range map[string]string{
		"Missing X server or $DISPLAY":       "**A clue, not proven:** the program wants to open a window",
		"TERM environment variable not set.": "**A clue, not proven:** `TERM` is not set",
	} {
		b.write("log.txt", text+"\n")
		if out, _ := b.whynot(side{}, "summary", "--exit", "1", "log.txt"); !strings.Contains(out, want) {
			t.Error(out)
		}
	}
}
