//go:build !windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const supportsResourceLimits = true

func resourceID(kind string) (int, bool) {
	switch kind {
	case "stack":
		return syscall.RLIMIT_STACK, true
	case "as":
		return syscall.RLIMIT_AS, true
	case "fsize":
		return syscall.RLIMIT_FSIZE, true
	case "nproc":
		return rlimitNProc, true
	case "core":
		return syscall.RLIMIT_CORE, true
	}
	return 0, false
}

func fromRlimit(v uint64) *Limit {
	if isUnlimited(v) {
		return &Limit{Unlimited: true}
	}
	return &Limit{Value: v}
}

// probeResourceLimits reads the current process soft limits directly via Getrlimit.
func probeResourceLimits() Limits {
	var out Limits
	for _, spec := range resourceSpecs {
		res, ok := resourceID(spec.kind)
		if !ok {
			continue
		}
		var rlim syscall.Rlimit
		if err := syscall.Getrlimit(res, &rlim); err == nil {
			spec.set(&out, fromRlimit(uint64(rlim.Cur)))
		}
	}
	return out
}

// canSetResource reports whether the current account can recreate l for spec,
// along with the formatted hard limit on this system.
func canSetResource(spec resourceSpec, l *Limit) (bool, string) {
	if l == nil {
		return true, ""
	}
	res, ok := resourceID(spec.kind)
	if !ok {
		return false, "unknown"
	}
	var cur syscall.Rlimit
	if err := syscall.Getrlimit(res, &cur); err != nil {
		return false, "unknown"
	}
	maxStr := formatLimit(spec, fromRlimit(uint64(cur.Max)))
	// macOS rejects finite RLIMIT_AS values with EINVAL even when Max is unlimited.
	if runtime.GOOS == "darwin" && res == syscall.RLIMIT_AS && !l.Unlimited && !sameLimit(l, fromRlimit(uint64(cur.Cur))) {
		return false, maxStr
	}
	if l.Unlimited {
		return isUnlimited(uint64(cur.Max)), maxStr
	}
	return isUnlimited(uint64(cur.Max)) || l.Value <= uint64(cur.Max), maxStr
}

func runLimitHelper(fdStr string) {
	fd, err := strconv.Atoi(fdStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "whynot: invalid limit fd: %v\n", err)
		os.Exit(1)
	}
	f := os.NewFile(uintptr(fd), "limits")
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		fmt.Fprintf(os.Stderr, "whynot: reading limits: %v\n", err)
		os.Exit(1)
	}
	var cfg limitExecConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "whynot: decoding limits: %v\n", err)
		os.Exit(1)
	}
	var cleanEnv []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "WHYNOT_LIMIT_FD=") {
			cleanEnv = append(cleanEnv, kv)
		}
	}
	for _, spec := range resourceSpecs {
		l := spec.get(cfg.Limits)
		if l == nil {
			continue
		}
		res, ok := resourceID(spec.kind)
		if !ok {
			continue
		}
		var rlim syscall.Rlimit
		if err := syscall.Getrlimit(res, &rlim); err != nil {
			fmt.Fprintf(os.Stderr, "whynot: could not read %s: %v\n", spec.name, err)
			os.Exit(1)
		}
		want := toRlimVal(l)
		if !isUnlimited(uint64(rlim.Max)) && (isUnlimited(want) || want > uint64(rlim.Max)) {
			want = uint64(rlim.Max)
		}
		setLimit(&rlim.Cur, want)
		if err := syscall.Setrlimit(res, &rlim); err != nil {
			fmt.Fprintf(os.Stderr, "whynot: could not set %s: %v\n", spec.name, err)
			os.Exit(1)
		}
	}
	argv := make([]string, len(cfg.Argv))
	for i, a := range cfg.Argv {
		argv[i] = string(a)
	}
	path := string(cfg.Path)
	err = syscall.Exec(path, argv, cleanEnv)
	if errors.Is(err, syscall.ENOEXEC) {
		if isBinary(string(cfg.FullPath)) {
			fmt.Fprintf(os.Stderr, "%s: %v\n", argv[0], errBinary)
			os.Exit(126)
		}
		if strings.HasPrefix(path, "-") {
			path = "./" + path
		}
		args := append([]string{filepath.Base(string(cfg.Shell)), path}, argv[1:]...)
		path = string(cfg.Shell)
		err = syscall.Exec(path, args, cleanEnv)
	}
	// Name the file, as exec.Cmd does. startCode gets the error as it is, because
	// it would say 126 for an *os.PathError.
	fmt.Fprintf(os.Stderr, "fork/exec %s: %v\n", path, err)
	os.Exit(startCode(err))
}
