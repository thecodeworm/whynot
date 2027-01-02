package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestStackLimitExample(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	// Use a stack limit lower than both Linux (8192 KiB) and macOS (8176 KiB) defaults.
	b.write("v.sh", "#!/bin/sh\n[ \"$(ulimit -s)\" -gt 512 ]\n")
	if _, code := b.whynot(side{}, "record", "-o", "good.json", "--", "./v.sh"); code != 0 {
		t.Fatalf("good run exited %d", code)
	}
	if _, code := b.whynot(side{setup: "ulimit -s 256"}, "record", "-o", "bad.json", "--", "./v.sh"); code == 0 {
		t.Fatalf("bad run unexpectedly passed")
	}
	out, code := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
	if code != 0 {
		t.Fatalf("explain exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "stack size") || !strings.Contains(out, "ulimit -s ") {
		t.Fatalf("expected stack size cause and ulimit -s fix, got:\n%s", out)
	}
}

func TestOldRecordingLimitsNotCompared(t *testing.T) {
	t.Parallel()
	rawOld := `{"version":1,"id":"old","context":{"argv":["sh","-c","true"],"cwd":"/tmp","env":{"PATH":"/usr/bin:/bin"},"umask":18,"tty":[false,false,false]},"place":"terminal","os":"linux","arch":"amd64"}`
	var oldSnap Snapshot
	if err := json.Unmarshal([]byte(rawOld), &oldSnap); err != nil {
		t.Fatal(err)
	}
	if oldSnap.Context.Limits.any() {
		t.Fatalf("expected nil limits on old recording, got %+v", oldSnap.Context.Limits)
	}

	newSnap := oldSnap
	newSnap.Context = oldSnap.Context.clone()
	newSnap.Context.Limits = Limits{
		Stack: &Limit{Value: 8192 * 1024},
		AS:    &Limit{Unlimited: true},
		FSize: &Limit{Unlimited: true},
		NProc: &Limit{Value: 1024},
		Core:  &Limit{Value: 0},
	}

	_, _, factors, untested, _ := compare(newSnap, oldSnap, "", nil, true)
	if len(factors) != 0 || len(untested) != 0 {
		t.Fatalf("expected no differences with old recording, got factors=%+v untested=%v", factors, untested)
	}
	if diff := setupDiff(newSnap, oldSnap, ""); diff != "" {
		t.Fatalf("expected empty setupDiff with old recording, got:\n%s", diff)
	}
}

func TestRecordedZeroLimitIsDistinct(t *testing.T) {
	t.Parallel()
	ctx := Context{
		Argv:   []string{"true"},
		Cwd:    "/tmp",
		Env:    map[string]string{"PATH": "/usr/bin:/bin"},
		Limits: Limits{Core: &Limit{Value: 0}},
	}
	b, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"core":0`) {
		t.Fatalf("expected \"core\":0 in JSON, got %s", string(b))
	}
	var decoded Context
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Limits.Core == nil || decoded.Limits.Core.Unlimited || decoded.Limits.Core.Value != 0 {
		t.Fatalf("expected Core=0, got %+v", decoded.Limits.Core)
	}
	if decoded.Limits.Stack != nil {
		t.Fatalf("expected Stack=nil, got %+v", decoded.Limits.Stack)
	}

	good := Snapshot{Context: decoded}
	bad := Snapshot{Context: decoded.clone()}
	bad.Context.Limits.Core = &Limit{Unlimited: true}
	_, _, factors, _, _ := compare(good, bad, "", nil, true)
	if len(factors) != 1 || factors[0].Kind != "core" {
		t.Fatalf("expected core-file limit factor, got %+v", factors)
	}
	if *factors[0].Good != "0" || *factors[0].Bad != "unlimited" {
		t.Fatalf("unexpected factor values: good=%v bad=%v", *factors[0].Good, *factors[0].Bad)
	}
}

func TestResourceLimitCannotBeRecreated(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("stack.sh", "#!/bin/sh\n[ \"$(ulimit -s)\" -ge 1536 ]\n")
	b.whynot(side{setup: "ulimit -Ss 2048"}, "record", "-o", "good.json", "--", "./stack.sh")
	b.whynot(side{setup: "ulimit -Ss 512"}, "record", "-o", "bad.json", "--", "./stack.sh")
	b.whynot(side{setup: "ulimit -Ss 2048"}, "record", "-o", "also.json", "--", "sh", "-c", "exit 1")

	low := side{setup: "ulimit -s 1024"}
	if out, code := b.whynot(low, "explain", "--yes", "good.json", "bad.json"); code != 3 || !strings.Contains(out, "stack size: 2 MiB vs 512 KiB (this system may set at most 1 MiB)") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, _ := b.whynot(low, "explain", "--yes", "good.json", "also.json"); !strings.Contains(out, "stack size: both had 2 MiB") {
		t.Error(out)
	}
}

func TestMacOSAddressSpaceUntested(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-specific RLIMIT_AS behavior")
	}
	t.Parallel()
	good := Snapshot{Context: Context{
		Argv:   []string{"true"},
		Cwd:    "/tmp",
		Env:    map[string]string{"PATH": "/usr/bin:/bin"},
		Limits: Limits{AS: &Limit{Unlimited: true}},
	}}
	bad := Snapshot{Context: good.Context.clone()}
	bad.Context.Limits.AS = &Limit{Value: 1024 * 1024 * 1024}

	_, _, factors, untested, _ := compare(good, bad, "", nil, false)
	if len(factors) != 0 {
		t.Fatalf("expected AS not to be tested on macOS, got factors=%+v", factors)
	}
	if len(untested) != 1 || !strings.Contains(untested[0], "address-space limit") {
		t.Fatalf("expected address-space limit in untested, got %v", untested)
	}
}

func TestChildHelperPreservesArgvEnvAndNoShebang(t *testing.T) {
	needsUnix(t, "/bin/sh")
	t.Parallel()
	dir := t.TempDir()
	script := filepath.Join(dir, "check.sh")
	// Plain script without #! line to also exercise ENOEXEC fallback.
	if err := os.WriteFile(script, []byte("printf '%s|%s|%s\\n' \"$0\" \"${WHYNOT_LIMIT_FD:-clean}\" \"$(pwd)\"\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := Context{
		Argv:   []string{"./check.sh"},
		Cwd:    dir,
		Env:    map[string]string{"PATH": "/usr/bin:/bin"},
		Umask:  0o022,
		Limits: probeResourceLimits(),
	}
	res := replay(t.Context(), ctx, 5_000_000_000, nil, nil)
	if res.Code != 7 {
		t.Fatalf("expected exit code 7, got %d (problem=%q output=%q)", res.Code, res.Problem, res.Output)
	}
	if !strings.Contains(res.Output, "./check.sh|clean|") {
		t.Fatalf("expected preserved argv[0] and clean env, got %q", res.Output)
	}
}

// The limit helper names the file in its message, and keeps the exit code that
// startCode gives the error.
func TestReplayNamesTheFile(t *testing.T) {
	needsUnix(t, "programs that a #! line can name")
	t.Parallel()
	b := newBox(t)
	b.write("file", "not a directory\n")
	b.write("under.sh", "#!"+b.dir+"/file/sh\necho hi\n")
	b.write("loop.sh", "#!"+b.dir+"/loop\necho hi\n")
	if err := os.Symlink("loop", b.dir+"/loop"); err != nil {
		t.Fatal(err)
	}
	for script, why := range map[string]string{
		"under.sh": "not a directory",
		"loop.sh":  "too many levels of symbolic links",
	} {
		path := b.dir + "/" + script
		out, _ := b.whynot(side{}, "cron", "--yes", "--json", "--", path)
		if !strings.Contains(out, `"exit_code": 126`) {
			t.Errorf("%s: want exit code 126\n%s", script, out)
		}
		if want := "fork/exec " + path + ": " + why; !strings.Contains(out, want) {
			t.Errorf("%s: want %q\n%s", script, want, out)
		}
	}
}

func TestWindowsSkipsUnsupportedLimitsOnReplay(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific replay behavior")
	}
	t.Parallel()
	ctx := Context{
		Argv:   []string{"cmd", "/c", "echo", "ok"},
		Cwd:    t.TempDir(),
		Env:    map[string]string{"PATH": os.Getenv("PATH")},
		Limits: Limits{Stack: &Limit{Value: 8192 * 1024}},
	}
	res := replay(t.Context(), ctx, 5_000_000_000, nil, nil)
	if res.Code != 0 || res.Problem != "" {
		t.Fatalf("expected replay to succeed on Windows when limits are unsupported, got code=%d problem=%q output=%q", res.Code, res.Problem, res.Output)
	}
}
