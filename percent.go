package main

import "strings"

// cronCut is what cron makes of a line with a bare % in it.
type cronCut struct {
	Runs  string `json:"runs"`
	Input string `json:"input"`
	Fix   string `json:"fix"`
}

// crontabLine reads code the way cron does. In a crontab the first % ends the
// command, the rest is given to it as input with every other % as a line break,
// and only \% is a plain %. full is what cron runs once each bare % is written
// that way. cut is nil when cron would run all of it. Not every cron is the
// same: BusyBox leaves the line alone, and cronie keeps both characters of \\.
func crontabLine(code, cron string) (full string, cut *cronCut) {
	if cron == "busybox" {
		return code, nil
	}
	one := `\\`
	if cron == "vixie" {
		one = `\`
	}
	var whole, fixed strings.Builder
	var part [2]strings.Builder // the command, and its input
	n := 0
	for i := 0; i < len(code); i++ {
		switch {
		case strings.HasPrefix(code[i:], `\%`):
			i++
			whole.WriteByte('%')
			part[n].WriteByte('%')
			fixed.WriteString(`\%`)
		case strings.HasPrefix(code[i:], `\\`): // so a % after this is a bare one
			i++
			whole.WriteString(one)
			fixed.WriteString(`\\`)
			if n == 0 {
				part[0].WriteString(one)
			} else {
				part[1].WriteString(`\\`)
			}
		case code[i] == '%':
			whole.WriteByte('%')
			fixed.WriteString(`\%`)
			if n == 1 {
				part[1].WriteByte('\n')
			}
			n = 1
		default:
			whole.WriteByte(code[i])
			part[n].WriteByte(code[i])
			fixed.WriteByte(code[i])
		}
	}
	if n == 1 {
		cut = &cronCut{strings.TrimSpace(part[0].String()), part[1].String(), fixed.String()}
	}
	return whole.String(), cut
}

func (p printer) cut(c cronCut) {
	p.f("%s\n\n", p.bold("cron cuts this command off at the first %, often without an error:"))
	runs := clean(c.Runs, 300)
	if runs == "" {
		runs = "(nothing)"
	}
	p.f("  it runs       %s\n", runs)
	if c.Input != "" {
		p.f("  never runs    %s\n", clean(c.Input, 300))
	}
	p.f("\n%s write \\%% instead of %% in the crontab:\n\n  %s\n\n", p.style("36", "Fix:"), clean(c.Fix, 1000))
	p.f("Checking the rest, as if that were fixed.\n\n")
}
