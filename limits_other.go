//go:build !linux && !darwin && !windows

package main

import "syscall"

const rlimitNProc = 7

func isUnlimited(v uint64) bool {
	return v >= uint64(syscall.RLIM_INFINITY)
}

func toRlimVal(l *Limit) uint64 {
	if l.Unlimited {
		return uint64(syscall.RLIM_INFINITY)
	}
	return l.Value
}
