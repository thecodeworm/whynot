//go:build !linux

package main

// Only Linux can hand a program that left its group back to whynot. Elsewhere
// one that a test run starts with setsid keeps running, as it does after cron.
func adoptOrphans() {}

func endOrphans() {}
