package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanOlderThan(t *testing.T) {
	b := newBox(t)
	store := filepath.Join(b.dir, "store")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(store, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		files, _ := os.ReadDir(store)
		return len(files)
	}
	if out, code := b.whynot(side{}, "record", "-c", "true"); code != 0 {
		t.Fatal(out)
	}
	made := recordings(store)
	if len(made) != 1 {
		t.Fatalf("recordings: %v", made)
	}
	s, err := loadFile(made[0])
	if err != nil {
		t.Fatal(err)
	}
	old := s
	old.ID, old.Time = "old", time.Now().Add(-10*24*time.Hour)
	if _, err := old.save(filepath.Join(store, "old.json")); err != nil {
		t.Fatal(err)
	}
	write("damaged.json", "{")

	// A wrong value or a typo stops with 2 and deletes nothing.
	for _, args := range [][]string{
		{"--older-than"}, {"--older-than", ""}, {"--older-than", "week"},
		{"--older-than", "0d"}, {"--older-than", "-7d"}, {"--older-than", "7"},
		{"--older-than", "999999999999d"}, {"--older", "7d"},
		{"--older-than", "7d", "now"}, {"7d"},
	} {
		if out, code := b.whynot(side{}, append([]string{"clean"}, args...)...); code != 2 || count() != 3 {
			t.Fatalf("clean %q: code %d, %d files\n%s", args, code, count(), out)
		}
	}

	out, code := b.whynot(side{}, "clean", "--older-than", "7d")
	if code != 0 || !strings.Contains(out, "Deleted 1 ") {
		t.Fatalf("code %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(store, "old.json")); !os.IsNotExist(err) {
		t.Fatal("the old recording is still there")
	}
	if count() != 2 {
		t.Fatalf("the new and damaged files should stay, have %d", count())
	}
	if out, code := b.whynot(side{}, "clean", "--older-than=240h"); code != 0 || count() != 2 {
		t.Fatalf("code %d, %d files: %s", code, count(), out)
	}
}
