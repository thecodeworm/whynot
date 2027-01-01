package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWhoOwnsAFile(t *testing.T) {
	b := newBox(t)
	b.write("r.json", `{"version":1,"context":{"argv":["x"]}}`)
	if _, err := loadStored(b.dir + "/r.json"); err != nil {
		t.Errorf("a file from this account: %v", err)
	}
	// Everybody may read this one, and it belongs to Windows itself.
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadStored(filepath.Join(dir, "kernel32.dll")); !errors.Is(err, errNotMine) {
		t.Errorf("a file from another account: %v", err)
	}

	sid := func(s string) *windows.SID {
		t.Helper()
		id, err := windows.StringToSid(s)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	me, other := sid("S-1-5-21-1-2-3-1001"), sid("S-1-5-21-1-2-3-1002")
	admins, users := sid("S-1-5-32-544"), sid("S-1-5-32-545")
	for _, c := range []struct {
		name        string
		owner       *windows.SID
		admin, want bool
	}{
		{"mine", me, false, true},
		{"someone else's", other, true, false},
		{"the administrators', with their rights", admins, true, true},
		{"the administrators', without their rights", admins, false, false},
		{"another group's", users, true, false},
	} {
		if got := ownedBy(c.owner, me, c.admin); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
	if got, want := isAdmin(), windows.GetCurrentProcessToken().IsElevated(); got != want {
		t.Errorf("isAdmin says %v, but this process is elevated: %v", got, want)
	}
}

func TestSaveOverALink(t *testing.T) {
	b := newBox(t)
	b.write("real.json", "precious")
	link := filepath.Join(b.dir, "link.json")
	if err := os.Symlink(filepath.Join(b.dir, "real.json"), link); err != nil {
		t.Skip("this account may not make links: ", err)
	}
	for _, follow := range []bool{true, false} {
		if err := writeInto(link, []byte("new"), follow); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("follow %v: %v", follow, err)
		}
	}
	if err := writePrivate(link, []byte("new")); err == nil {
		t.Error("no error")
	}
	if body, _ := os.ReadFile(b.dir + "/real.json"); string(body) != "precious" {
		t.Errorf("wrote through the link: %q", body)
	}
}

// Any account can make a socket. Like a link, it is a file that Windows does not
// read as one, so it takes the same way through openToWrite.
func TestSaveOverASocket(t *testing.T) {
	b := newBox(t)
	path := filepath.Join(b.dir, "s.json")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Skip("no sockets with a name here: ", err)
	}
	defer l.Close()
	if err := writePrivate(path, []byte("new")); err == nil || !strings.Contains(err.Error(), "not a normal file") {
		t.Errorf("got %v", err)
	}
}

// A file that another program has open cannot be replaced, but it can be
// written to.
func TestSaveOverAFileInUse(t *testing.T) {
	b := newBox(t)
	b.write("r.json", strings.Repeat("old", 100))
	f, err := os.Open(b.dir + "/r.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := writePrivate(b.dir+"/r.json", []byte("new")); err != nil {
		t.Error(err)
	}
	if body, _ := os.ReadFile(b.dir + "/r.json"); string(body) != "new" {
		t.Errorf("got %.20q", body)
	}
	if left, _ := filepath.Glob(b.dir + "/.whynot*"); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	// One that may not be written to stays as it is.
	b.write("keep.json", "keep")
	if err := os.Chmod(b.dir+"/keep.json", 0o444); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(b.dir+"/keep.json", []byte("new")); err == nil {
		t.Error("replaced a read-only file")
	}
	_ = os.Chmod(b.dir+"/keep.json", 0o600)
}
