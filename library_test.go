package main

import (
	"strings"
	"testing"
)

func TestLibraryClue(t *testing.T) {
	const missing, mac, newer = "the library `libpq.so.5` is not installed here", "`brew reinstall`", "built for a newer Linux"
	for output, want := range map[string]string{
		"./app: error while loading shared libraries: libpq.so.5: cannot open shared object file: No such file or directory": missing,
		"dyld[123]: Library not loaded: /opt/homebrew/opt/icu4c/lib/libicuuc.73.dylib":                                       mac,
		"dyld: Library not loaded: @rpath/libfoo.dylib\n  Referenced from: /usr/local/bin/app\n  Reason: image not found":    mac,
		"./app: /lib/x86_64-linux-gnu/libc.so.6: version `GLIBC_2.34' not found (required by ./app)":                         newer,

		// About something other than the age of the system.
		"./app: /lib/x86_64-linux-gnu/libstdc++.so.6: version `GLIBCXX_3.4.30' not found (required by ./app)": "",
		"./app: /lib/libssl.so.1.1: version `OPENSSL_1_1_1' not found (required by ./app)":                    "",
		"error: version `2.34' not found": "",

		// The library is there, but cannot be used.
		"./app: error while loading shared libraries: libpq.so.5: cannot open shared object file: Permission denied":                                    "",
		"dyld[123]: Library not loaded: /opt/x/libfoo.dylib\n  Reason: tried: '/opt/x/libfoo.dylib' (mach-o file, but is an incompatible architecture)": "",

		// Names that could change the Markdown around them.
		"./app: error while loading shared libraries: `<b>x: cannot open shared object file: No such file or directory": "",
		"dyld[123]: Library not loaded: /opt/`x`.dylib":                                                                 "",
	} {
		if got := errorClue(output); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", output, got, want)
		}
	}
}

// LD_LIBRARY_PATH is a possible reason, and only on Linux.
func TestLibraryPathIsOnlyPossible(t *testing.T) {
	got := errorClue("./app: error while loading shared libraries: libpq.so.5: cannot open shared object file: No such file or directory")
	if !strings.Contains(got, "It can also be") || !strings.Contains(got, "`LD_LIBRARY_PATH`") {
		t.Errorf("got %q", got)
	}
	if got := errorClue("dyld[123]: Library not loaded: /opt/homebrew/lib/libfoo.dylib"); strings.Contains(got, "LD_LIBRARY_PATH") {
		t.Errorf("got %q", got)
	}
}

func TestLibraryIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("log.txt", "./app: error while loading shared libraries: libpq.so.5: cannot open shared object file: No such file or directory\n")
	if out, _ := b.whynot(side{}, "summary", "--exit", "127", "log.txt"); !strings.Contains(out, "**A clue, not proven:** the library `libpq.so.5` is not installed here") {
		t.Error(out)
	}
	b.write("log.txt", "./app: /lib/libstdc++.so.6: version `GLIBCXX_3.4.30' not found (required by ./app)\n")
	if out, _ := b.whynot(side{}, "summary", "--exit", "1", "log.txt"); !strings.Contains(out, "found no clue") {
		t.Error(out)
	}
}
