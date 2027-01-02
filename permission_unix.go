//go:build unix

package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// How programs name a path they may not use. Only plain characters count, so
// the path can be repeated in Markdown.
var deniedPath = []*regexp.Regexp{
	regexp.MustCompile(quotedPath + `: Permission denied`),
	regexp.MustCompile(`(?:Permission denied: |EACCES: permission denied, \w+ )'([\pL\pN_./+@ -]+)'`),
	regexp.MustCompile(`(?m)permission denied: ([\pL\pN_./+@ -]+)$`), // zsh
}

var (
	// Not "Permission denied (publickey)", which is about a login.
	deniedLast = regexp.MustCompile(`^(.+?): Permission denied(?:$|[^ ]| [^(])`)
	epermLast  = regexp.MustCompile(`^(.+?): Operation not permitted(?:$|[^ ]| [^(])`)
	epermPath  = []*regexp.Regexp{
		regexp.MustCompile(quotedPath + `: Operation not permitted`),
		regexp.MustCompile(`(?:Operation not permitted: |EPERM: operation not permitted, \w+ )'([\pL\pN_./+@ -]+)'`),
		regexp.MustCompile(`(?m)operation not permitted: ([\pL\pN_./+@ -]+)$`), // zsh
	}
	// What a program says it was doing. The last part of the text has it, or the
	// name of the program does.
	writes  = regexp.MustCompile(`(?i)\b(?:create|creating|touch|write|writing|overwrite)\b[^:]*$|(?:^|: )(?:touch|mkdir|tee): `)
	removes = regexp.MustCompile(`(?i)\b(?:remove|unlink|move|rename)\b[^:]*$|(?:^|: )(?:rm|rmdir|mv): `)

	// "Operation not permitted" is about what is asked, not about the file's
	// permissions, so only say something when it is clear.
	notOwner = regexp.MustCompile(`(?m)\bchown: .*Operation not permitted`)
	notMine  = regexp.MustCompile(`(?m)\bchmod: .*Operation not permitted`)
	setClock = regexp.MustCompile(`(?m)\bdate: (?:cannot set date|settimeofday).*(?:Operation not permitted|Permission denied)`)
)

// permissionClue looks up the path an error names, and says whose it is. cwd is
// where relative paths start, or "" when that is not known. code is the exit
// code: a shell gives 126 for a program that may not be run.
func permissionClue(output, cwd string, code int) string {
	output = here(output)
	if os.Geteuid() != 0 {
		ran := account(os.Geteuid())
		switch {
		case notOwner.MatchString(output):
			return fmt.Sprintf("only root may give a file to another account, and this ran as %s.", ran)
		case notMine.MatchString(output):
			return fmt.Sprintf("only root and the owner of a file may change its permissions, and this ran as %s.", ran)
		case setClock.MatchString(output):
			return fmt.Sprintf("only root may set the clock, and this ran as %s.", ran)
		}
	}
	need := func(line string) int {
		switch {
		case removes.MatchString(line):
			return canRemove
		case writes.MatchString(line):
			return canWrite
		case code == 126:
			return canRun
		}
		return 0
	}
	for _, l := range strings.Split(output, "\n") {
		if m := deniedLast.FindStringSubmatch(l); m != nil {
			if before, path := pathAtEnd(m[1]); path != "" {
				if c := whyDenied(path, cwd, need(before), onNoexec); c != "" {
					return c
				}
			}
		}
		for _, re := range deniedPath {
			if m := re.FindStringSubmatchIndex(l); m != nil {
				if c := whyDenied(l[m[2]:m[3]], cwd, need(l[:m[2]]), onNoexec); c != "" {
					return c
				}
			}
		}
	}
	if runtime.GOOS == "darwin" {
		if c := macPrivacyClue(output, cwd); c != "" {
			return c
		}
	}
	return ""
}

// macPrivacyClue explains macOS TCC "Operation not permitted" errors for
// protected user folders such as Documents, Desktop and Downloads.
func macPrivacyClue(output, cwd string) string {
	home, _ := os.UserHomeDir()
	output = here(output)
	check := func(path string) string {
		folder := macProtectedFolder(path, cwd, home)
		if folder == "" {
			return ""
		}
		return fmt.Sprintf(
			"macOS blocks background jobs from reading %s unless they have Full Disk Access. Check System Settings -> Privacy & Security -> Full Disk Access (giving cron access lets every cron job read all your files; moving the files out of %s avoids that).",
			folder, folder,
		)
	}
	for _, l := range strings.Split(output, "\n") {
		if m := epermLast.FindStringSubmatch(l); m != nil {
			if _, path := pathAtEnd(m[1]); path != "" {
				if c := check(path); c != "" {
					return c
				}
			}
		}
		for _, re := range epermPath {
			if m := re.FindStringSubmatchIndex(l); m != nil {
				if c := check(l[m[2]:m[3]]); c != "" {
					return c
				}
			}
		}
	}
	return ""
}

func macProtectedFolder(name, cwd, home string) string {
	if cwd == "" && !filepath.IsAbs(name) {
		return ""
	}
	p := name
	if !filepath.IsAbs(p) {
		p = cwd + "/" + p // not Join, which would undo link/..
	}
	p = filepath.Clean(p)
	var rel string
	if home != "" {
		if r, err := filepath.Rel(filepath.Clean(home), p); err == nil && r != "." && !strings.HasPrefix(r, "..") {
			rel = r
		}
	}
	if rel == "" {
		// Also recognize /Users/<name>/<folder> when HOME differs (e.g. a
		// recording from another account or a test with a custom HOME).
		if rest, ok := strings.CutPrefix(p, "/Users/"); ok {
			if _, after, ok := strings.Cut(rest, "/"); ok {
				rel = after
			}
		}
	}
	if rel == "" {
		return ""
	}
	for _, folder := range []string{
		"Documents",
		"Desktop",
		"Downloads",
		"Library/Mail",
		"Library/Messages",
		"Library/Safari",
		"Library/Calendars",
		"Library/Reminders",
		"Library/Cookies",
		"Library/HomeKit",
		"Library/Mobile Documents",
		"Library/Application Support/AddressBook",
		"Library/Application Support/com.apple.TCC",
		"Pictures/Photos Library.photoslibrary",
	} {
		if rel == folder || strings.HasPrefix(rel, folder+"/") {
			return folder
		}
	}
	return ""
}

const (
	canRun    = 1
	canWrite  = 2
	canRead   = 4
	canRemove = 8 // which depends on the folder it is in
)

// whyDenied says why this account may not use a file. need is what the command
// wanted to do with it, or 0 if the error does not say. noexec tells whether the
// disk that holds a path lets no program start.
func whyDenied(name, cwd string, need int, noexec func(string) bool) string {
	if cwd == "" && !filepath.IsAbs(name) {
		return ""
	}
	p, what := name, "file"
	if !filepath.IsAbs(p) {
		p = cwd + "/" + p // not Join, which would undo link/..
	}
	st, err := os.Stat(p)
	if os.IsNotExist(err) || (err == nil && need == canRemove) { // look at its folder
		name, p, what, need = filepath.Dir(name), filepath.Dir(p), "folder", canWrite
		if name == "." {
			name = cwd
		}
		st, err = os.Stat(p)
	}
	if err != nil {
		return ""
	}
	if st.IsDir() {
		what = "folder"
	}
	if !plainPath.MatchString(name) {
		name = "it"
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	me, owner := os.Geteuid(), int(sys.Uid)
	may := func(how uint32) bool { return syscall.Access(p, how) == nil }
	notAProgram := what == "file" && need != canWrite && st.Mode()&0o111 == 0
	if notAProgram && (need == canRun || (may(canWrite) && may(canRead))) {
		s := fmt.Sprintf("the file `%s` may not be run as a program. If it should be, use `chmod +x`.", name)
		if owner != me && me != 0 {
			s += fmt.Sprintf(" It belongs to %s, so this account cannot do that.", account(owner))
		}
		return s
	}
	// Checked before asking may(canRun), which also says no on such a disk.
	if what == "file" && (need == canRun || (need == 0 && may(canWrite) && may(canRead))) && hasRunBit(st.Mode(), sys) && noexec(p) {
		s := fmt.Sprintf("the disk that holds `%s` is mounted with `noexec`, so no program on it can start. Move the file to another disk.", name)
		if name != "it" {
			s += fmt.Sprintf(" If it is a shell script, `sh %s` also works.", shellQuote(name))
		}
		return s
	}
	if (need == 0 && may(canWrite) && may(canRead)) || (need == canWrite && may(canWrite)) || (need == canRun && may(canRun)) {
		return "" // it works for this account, so the reason is somewhere else
	}
	if owner == me {
		return fmt.Sprintf("the %s `%s` is yours, but its permissions (%03o) do not allow this. `chmod` changes them.", what, name, st.Mode().Perm())
	}
	s := fmt.Sprintf("the %s `%s` belongs to %s, and this ran as %s", what, name, account(owner), account(me))
	if notAProgram {
		return s + ", which may not change it. If the command tried to run it instead: it is not set to run as a program (`chmod +x`)."
	}
	if owner == 0 {
		return s + ". Running the command once with sudo can cause that."
	}
	return s + "."
}

// hasRunBit says whether a file's permissions let this account run it. Unlike
// access, it does not look at the disk.
func hasRunBit(mode os.FileMode, sys *syscall.Stat_t) bool {
	bit := os.FileMode(0o001)
	switch me := os.Geteuid(); {
	case me == 0:
		bit = 0o111
	case int(sys.Uid) == me:
		bit = 0o100
	default:
		groups, _ := os.Getgroups()
		if int(sys.Gid) == os.Getegid() || slices.Contains(groups, int(sys.Gid)) {
			bit = 0o010
		}
	}
	return mode&bit != 0
}

func account(uid int) string {
	id := strconv.Itoa(uid)
	if u, err := user.LookupId(id); err == nil && plainPath.MatchString(u.Username) {
		return u.Username
	}
	return "user " + id
}
