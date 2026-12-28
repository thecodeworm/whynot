//go:build windows

package main

import (
	"fmt"
	"os"
)

const supportsResourceLimits = false

func probeResourceLimits() Limits {
	return Limits{}
}

func canSetResource(_ resourceSpec, l *Limit) (bool, string) {
	if l == nil {
		return true, ""
	}
	return false, "unsupported on Windows"
}

func runLimitHelper(_ string) {
	fmt.Fprintln(os.Stderr, "whynot: resource limits are not supported on Windows")
	os.Exit(1)
}
