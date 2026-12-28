//go:build linux

package main

const rlimitNProc = 6

func isUnlimited(v uint64) bool {
	return v == ^uint64(0)
}

func toRlimVal(l *Limit) uint64 {
	if l.Unlimited {
		return ^uint64(0)
	}
	return l.Value
}
