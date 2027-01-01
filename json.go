package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// The JSON output. Fields may be added, but existing ones keep their meaning.

type jsonDifference struct {
	Kind  string  `json:"kind"`
	Name  string  `json:"name"`
	Works *string `json:"works"` // null means not set
	Fails *string `json:"fails"`
}

// diff compares two setups without deciding which works.
type jsonSetupDifference struct {
	Kind   string  `json:"kind"`
	Name   string  `json:"name"`
	First  *string `json:"first"` // null means not set
	Second *string `json:"second"`
}

type jsonSetupDiff struct {
	Differences []jsonSetupDifference `json:"differences"`
	Untested    []string              `json:"untested"`
	Hidden      []string              `json:"hidden"`
	About       []string              `json:"setup_notes"`
}

type jsonCause struct {
	jsonDifference
	Message string `json:"message"`
	Fix     string `json:"fix"`
}

type jsonDifferences struct {
	Differences []jsonDifference `json:"differences"`
	Untested    []string         `json:"untested"`
	Hidden      []string         `json:"hidden"`
	Cut         *cronCut         `json:"cut_at_percent,omitempty"`
	About       []string         `json:"setup_notes"`
}

type jsonAnswer struct {
	Status        string      `json:"status"`
	Differences   int         `json:"differences"`
	Runs          int         `json:"runs"`
	Causes        []jsonCause `json:"causes"`
	Notes         []string    `json:"notes"`
	Clue          string      `json:"clue"`
	OddCharacters []string    `json:"odd_characters"`
	ExitCode      int         `json:"exit_code"`
	TimedOut      bool        `json:"timed_out"`
	Error         string      `json:"error"`
	Untested      []string    `json:"untested"`
	Hidden        []string    `json:"hidden"`
	Cut           *cronCut    `json:"cut_at_percent,omitempty"`
	About         []string    `json:"setup_notes"`
}

type jsonRecording struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Place    string    `json:"place"`
	Command  string    `json:"command"`
	ExitCode int       `json:"exit_code"`
}

func printJSON(v any) int {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fail("%v", err)
	}
	fmt.Fprintln(os.Stdout, string(escapeUnseen(b)))
	return 0
}

// escapeUnseen writes characters that control a terminal, or that change how
// text around them looks, as \u202e. They mean the same in JSON, and cannot do
// anything when someone prints the file.
func escapeUnseen(b []byte) []byte {
	var out []byte
	for _, r := range string(b) {
		switch {
		case r != 0x7f && (r < 0x80 || r > 0x9f) && !unicode.Is(unicode.Cf, r):
			out = utf8.AppendRune(out, r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			out = fmt.Appendf(out, `\u%04x\u%04x`, hi, lo)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
	}
	return out
}

// list turns a missing list into [], which is easier to use than null.
func list(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (f Factor) json() jsonDifference {
	value := func(v *string) *string {
		if v == nil || f.Kind != "env" || (!f.Hidden && *v != hiddenValue && !isSecret(f.Name, *v)) {
			return v
		}
		return ptr("(hidden)")
	}
	return jsonDifference{f.Kind, f.Name, value(f.Good), value(f.Bad)}
}

func differences(fs []Factor, untested, hidden []string) jsonDifferences {
	d := jsonDifferences{Differences: []jsonDifference{}, Untested: list(untested), Hidden: list(hidden), About: []string{}}
	for _, f := range fs {
		d.Differences = append(d.Differences, f.json())
	}
	return d
}

func setupDifferences(fs []Factor, untested, hidden []string) jsonSetupDiff {
	d := jsonSetupDiff{Differences: []jsonSetupDifference{}, Untested: list(untested), Hidden: list(hidden), About: []string{}}
	for _, f := range fs {
		v := f.json() // use the same secret handling as the other JSON reports
		d.Differences = append(d.Differences, jsonSetupDifference{v.Kind, v.Name, v.Works, v.Fails})
	}
	return d
}

func (r Report) answer(recordedExit int, recordedErr string) jsonAnswer {
	a := jsonAnswer{
		Status: r.Status, Differences: r.Total, Runs: r.Runs, Causes: []jsonCause{}, Notes: list(r.Notes),
		Clue: r.reportClue(recordedExit, recordedErr), OddCharacters: list(r.Odd),
		ExitCode: r.Failure.Code, TimedOut: r.Failure.TimedOut, Error: r.Failure.Output,
		Untested: list(r.Untested), Hidden: list(r.Unchecked), Cut: r.Cut, About: list(r.About),
	}
	if len(r.Causes) == 0 {
		return a
	}
	lost := lostProgram(r.Failure.Output, r.Fixed)
	_, script := noShebang(r.Fixed)
	p := printer{}
	for _, f := range r.Causes {
		a.Causes = append(a.Causes, jsonCause{f.json(), p.cause(f, lost, r.BadPlace, script), fix(f, r.BadPlace, r.Fixed, lost)})
	}
	return a
}

func listing(all []Snapshot) []jsonRecording {
	out := []jsonRecording{}
	for _, s := range all {
		out = append(out, jsonRecording{s.ID, s.Time, s.Place, s.Context.command(), s.ExitCode})
	}
	return out
}
