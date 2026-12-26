package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// How programs name a path they may not use. Only plain characters count, so
// the path can be repeated in Markdown.
var deniedPath = []*regexp.Regexp{
	regexp.MustCompile(`['‘]([\pL\pN_./+@ -]+)['’]: Permission denied`),
	regexp.MustCompile(`(?m)(?:^|[\s:])([\pL\pN_./+@-]+): (?:Permission denied|Operation not permitted)`),
	regexp.MustCompile(`(?:Permission denied: |EACCES: permission denied, \w+ )'([\pL\pN_./+@ -]+)'`),
	regexp.MustCompile(`(?m)permission denied: ([\pL\pN_./+@-]+)$`), // zsh
}

// permissionClue looks up the path an error names, and says whose it is.
func permissionClue(output, cwd string) string {
	for _, re := range deniedPath {
		for _, m := range re.FindAllStringSubmatch(output, 5) {
			if c := whyDenied(m[1], cwd); c != "" {
				return c
			}
		}
	}
	return ""
}

const (
	canRun   = 1
	canWrite = 2
	canRead  = 4
)

func whyDenied(name, cwd string) string {
	if cwd == "" {
		return ""
	}
	p, what := name, "file"
	if !filepath.IsAbs(p) {
		p = cwd + "/" + p // not Join, which would undo link/..
	}
	st, err := os.Stat(p)
	if os.IsNotExist(err) { // it could not be created, so look at its folder
		name, p, what = filepath.Dir(name), filepath.Dir(p), "folder"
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
	if syscall.Access(p, canWrite) == nil && syscall.Access(p, canRead) == nil {
		if what == "file" && syscall.Access(p, canRun) != nil {
			return fmt.Sprintf("the file `%s` may not be run as a program. If it should be, use `chmod +x`.", name)
		}
		return "" // it works for this account, so the reason is somewhere else
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	me := os.Geteuid()
	if int(sys.Uid) == me {
		return fmt.Sprintf("the %s `%s` is yours, but its permissions (%03o) do not allow this. `chmod` changes them.", what, name, st.Mode().Perm())
	}
	s := fmt.Sprintf("the %s `%s` belongs to %s, and this ran as %s.", what, name, account(int(sys.Uid)), account(me))
	if sys.Uid == 0 {
		s += " Running the command once with sudo can cause that."
	}
	return s
}

func account(uid int) string {
	id := strconv.Itoa(uid)
	if u, err := user.LookupId(id); err == nil && plainPath.MatchString(u.Username) {
		return u.Username
	}
	return "user " + id
}
