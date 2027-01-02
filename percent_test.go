package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// FuzzCrontabLine starts with the cases normal cron tests cover. For vixie and
// cronie, fixing the first bare percent must remove every later cut and leave
// the code cron would run unchanged.
func FuzzCrontabLine(f *testing.F) {
	for _, code := range []string{
		`echo hi`,
		`date +\%F`,
		`date +%Y > r2; echo second`,
		`cat > r4 %one%two\%x`,
		`cat >r1 -A - x\\%y`,
		`echo 'p\\\\%in'`,
		`echo 'a\\\%b' c\d`,
		`%`,
		`echo 'a\\b' 50\%`,
		`echo 'a\\b' % x`,
	} {
		f.Add(code)
	}
	f.Fuzz(func(t *testing.T, code string) {
		if strings.IndexByte(code, 0) >= 0 {
			return
		}
		for _, cron := range []string{"vixie", "cronie"} {
			full, cut := crontabLine(code, cron)
			if cut == nil {
				continue
			}
			fixedFull, fixedCut := crontabLine(cut.Fix, cron)
			if fixedCut != nil {
				t.Errorf("%s: %q fix %q is still cut: %+v", cron, code, cut.Fix, fixedCut)
			}
			if fixedFull != full {
				t.Errorf("%s: %q fix %q runs %q, want %q", cron, code, cut.Fix, fixedFull, full)
			}
		}
	})
}

// The expected values are what cron did with these lines on Debian 13 and
// Ubuntu 24.04, where it turns \\ into \.
func TestCrontabLine(t *testing.T) {
	for _, c := range []struct{ code, full, runs, input, fix string }{
		{`echo hi`, `echo hi`, ``, ``, ``},
		{`date +\%F`, `date +%F`, ``, ``, ``},
		{`date +%Y > r2; echo second`, `date +%Y > r2; echo second`, `date +`, `Y > r2; echo second`, `date +\%Y > r2; echo second`},
		{`cat > r4 %one%two\%x`, `cat > r4 %one%two%x`, `cat > r4`, "one\ntwo%x", `cat > r4 \%one\%two\%x`},
		{`cat >r1 -A - x\\%y`, `cat >r1 -A - x\%y`, `cat >r1 -A - x\`, `y`, `cat >r1 -A - x\\\%y`},
		{`echo 'p\\\\%in'`, `echo 'p\\%in'`, `echo 'p\\`, `in'`, `echo 'p\\\\\%in'`},
		{`echo 'a\\\%b' c\d`, `echo 'a\%b' c\d`, ``, ``, ``},
		{`%`, `%`, ``, ``, `\%`},
	} {
		full, cut := crontabLine(c.code, "vixie")
		if full != c.full {
			t.Errorf("%s: full %q", c.code, full)
		}
		if (cut == nil) != (c.fix == "") || (cut != nil && *cut != cronCut{c.runs, c.input, c.fix}) {
			t.Errorf("%s: got %+v", c.code, cut)
		}
	}
}

// What Fedora 45, AlmaLinux 9, openSUSE, Arch and Alpine 3 did.
func TestOtherCronsReadPercent(t *testing.T) {
	code := `echo 'a\\b' 50\%`
	if full, cut := crontabLine(code, "cronie"); full != `echo 'a\\b' 50%` || cut != nil {
		t.Errorf("cronie: %q, %+v", full, cut)
	}
	if _, cut := crontabLine(`echo 'a\\b' % x`, "cronie"); cut == nil || cut.Runs != `echo 'a\\b'` {
		t.Errorf("cronie: %+v", cut)
	}
	for _, code := range []string{code, "date +%Y; echo %"} {
		if full, cut := crontabLine(code, "busybox"); full != code || cut != nil {
			t.Errorf("BusyBox: %q, %+v", full, cut)
		}
	}
}

func TestCronPercentWarning(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	const warning = "cron treats % as a line break"
	want := 1
	if thisSystem().cron().name == "busybox" {
		want = 0
	}
	out, exit := b.whynot(side{}, "cron", "--yes", "--", "date", "+%Y")
	if exit != 0 || strings.Count(out, warning) != want {
		t.Errorf("cron: exit %d\n%s", exit, out)
	}
	for place, count := range map[string]int{"cron": want, "ci": 0} {
		out, exit := b.whynot(side{}, place, "--yes", "--json", "--", "date", "+%Y")
		var a jsonAnswer
		if err := json.Unmarshal([]byte(out), &a); err != nil || exit != 0 {
			t.Fatalf("%s: exit %d, %v\n%s", place, exit, err, out)
		}
		if strings.Count(strings.Join(a.About, "\n"), warning) != count || a.Cut != nil {
			t.Errorf("%s: %s", place, out)
		}
	}
}

func TestCronCutsAtPercent(t *testing.T) {
	t.Parallel()
	if thisSystem().cron().name == "busybox" {
		t.Skip("% is nothing special to BusyBox cron")
	}
	b := newBox(t)
	code := "date +%Y >/dev/null; touch second"
	out, exit := b.whynot(side{}, "cron", "--yes", "-c", code)
	for _, w := range []string{"it runs       date +\n", "never runs    Y >/dev/null; touch second", `date +\%Y >/dev/null`, "It works there too"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q\n%s", w, out)
		}
	}
	if exit != 1 {
		t.Errorf("exit %d, want 1", exit)
	}
	out, exit = b.whynot(side{}, "cron", "--yes", "--json", "-c", code)
	var a jsonAnswer
	if err := json.Unmarshal([]byte(out), &a); err != nil || exit != 1 || a.Cut == nil || a.Cut.Runs != "date +" {
		t.Errorf("exit %d, %v\n%s", exit, err, out)
	}
	out, exit = b.whynot(side{}, "cron", "--yes", "-c", `date +\%Y`)
	if exit != 0 || strings.Contains(out, "cuts this") {
		t.Errorf("escaped: exit %d\n%s", exit, out)
	}
	if out, exit = b.whynot(side{}, "ci", "--yes", "-c", "date +%Y"); exit != 0 || strings.Contains(out, "%") {
		t.Errorf("ci: exit %d\n%s", exit, out)
	}
}
