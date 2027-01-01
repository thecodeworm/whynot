package main

import (
	"strings"
	"testing"
)

func TestNetworkClue(t *testing.T) {
	const name, refused = "could not be looked up", "nothing listens on"
	for output, want := range map[string]string{
		"curl: (6) Could not resolve host: api.example.com":                                     name,
		"ping: api.example.com: Temporary failure in name resolution":                           name,
		"Error: getaddrinfo ENOTFOUND api.example.com":                                          name,
		`connection to server at "localhost" (127.0.0.1), port 5432 failed: Connection refused`: refused,
		"Error: connect ECONNREFUSED 127.0.0.1:5432":                                            refused,

		// About something else.
		"docker: Error response from daemon: pull access denied for nope": "",
		"sh: ./script.sh: Permission denied":                              "",
	} {
		got := errorClue(output)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want %q", output, got, want)
		}
	}
}

func TestNetworkClueSaysLocalhostOnlyForThisMachine(t *testing.T) {
	here := `connection to server at "localhost" (127.0.0.1), port 5432 failed: Connection refused`
	if got := errorClue(here); !strings.Contains(got, "localhost") || !strings.Contains(got, "port 5432") {
		t.Errorf("%q: got %q, want it to name the local port", here, got)
	}
	if got := errorClue("Error: connect ECONNREFUSED 127.0.0.1:5432"); !strings.Contains(got, "localhost") {
		t.Errorf("a loopback address is this machine: got %q", got)
	}
	// Another host gets no word about localhost, and is named.
	there := `connection to server at "db.internal" (10.0.0.5), port 5432 failed: Connection refused`
	got := errorClue(there)
	if strings.Contains(got, "localhost") {
		t.Errorf("%q: got %q, want no word about localhost for another host", there, got)
	}
	if !strings.Contains(got, "`db.internal`") || !strings.Contains(got, "port 5432") {
		t.Errorf("%q: got %q, want it to name the host and port", there, got)
	}
}

func TestNetworkClueRepeatsOnlyPlainNames(t *testing.T) {
	odd := "curl: (6) Could not resolve host: <b>api.example.com</b>"
	got := errorClue(odd)
	if got == "" {
		t.Fatalf("%q: got no clue", odd)
	}
	if strings.Contains(got, "<b>") || strings.Contains(got, "api.example.com") {
		t.Errorf("%q: got %q, want no name taken from the output", odd, got)
	}
	// A plain name is repeated as it is.
	plain := "curl: (6) Could not resolve host: api.example.com"
	if got := errorClue(plain); !strings.Contains(got, "`api.example.com`") {
		t.Errorf("%q: got %q, want the host named", plain, got)
	}
}

// A log that also says a program is missing gets the network clue: summaryClue
// asks the errors first, and a message says more than a missing program.
func TestNetworkClueWinsOverAMissingProgram(t *testing.T) {
	c := Context{Env: map[string]string{"PATH": "/usr/bin:/bin"}, Cwd: "/"}
	out := "node: command not found\nError: connect ECONNREFUSED 127.0.0.1:5432\n"
	if got := summaryClue(127, out, c); !strings.Contains(got, "nothing listens on port 5432") {
		t.Errorf("got %q, want the network clue", got)
	}
}
