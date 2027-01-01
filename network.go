package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Words for a name that could not be looked up, from curl, ping and Node.
var (
	nameCurl = regexp.MustCompile(`curl: \(\d+\) Could not resolve host: ([^\s;]+)`)
	namePing = regexp.MustCompile(`([\w.-]+): (?:Temporary failure in name resolution|Name or service not known|nodename nor servname provided)`)
	nameNode = regexp.MustCompile(`getaddrinfo (?:EAI_AGAIN|ENOTFOUND) ([\w.-]+)`)
)

// Words for a port where nothing listens, from psql and Node.
var (
	refusedPsql = regexp.MustCompile(`connection to server at "([^"]+)" \(([^)]*)\), port (\d+) failed: Connection refused`)
	refusedNode = regexp.MustCompile(`ECONNREFUSED ([\w.\-\[\]:]+)`)
)

// networkClue explains a server that a command could not reach: a name that was
// not found, or a port where nothing listens.
func networkClue(output string) string {
	if s := nameClue(output); s != "" {
		return s
	}
	return refusedClue(output)
}

// nameClue explains a name that this machine could not look up.
func nameClue(output string) string {
	host, found := "", false
	for _, re := range []*regexp.Regexp{nameCurl, nameNode, namePing} {
		if m := re.FindStringSubmatch(output); m != nil {
			host, found = plainHost(m[1]), true
			break
		}
	}
	if !found {
		return ""
	}
	said := "a name in the output could not be looked up"
	if host != "" {
		said = fmt.Sprintf("`%s` could not be looked up", host)
	}
	return said + ": this machine has no working name lookup for it, so it has no network, no DNS server, or no such name."
}

// refusedClue explains a port that nothing answers on.
func refusedClue(output string) string {
	if m := refusedPsql.FindStringSubmatch(output); m != nil {
		return refusedAt(m[1], m[3])
	}
	if m := refusedNode.FindStringSubmatch(output); m != nil {
		if i := strings.LastIndex(m[1], ":"); i > 0 {
			return refusedAt(m[1][:i], m[1][i+1:])
		}
		return refusedAt(m[1], "")
	}
	return ""
}

// refusedAt names the host and port. Every machine and container has its own
// localhost, so a service there has to run in this one, and no other host.
func refusedAt(host, port string) string {
	h, p := plainHost(strings.Trim(host, "[]")), plainHost(port)
	said := "nothing listens on that port"
	switch {
	case h != "" && p != "":
		said = fmt.Sprintf("nothing listens on port %s on `%s`", p, h)
	case h != "":
		said = fmt.Sprintf("nothing listens on that port on `%s`", h)
	}
	if local(h) {
		return said + ". Every machine and container has its own localhost, so the service has to be running in this one."
	}
	return said + ", or the server there refuses connections from this address."
}

// local reports whether a host is this machine's own loopback.
func local(host string) bool {
	return host == "localhost" || host == "::1" || host == "0.0.0.0" || strings.HasPrefix(host, "127.")
}

// plainHost keeps a host name made only of the characters a host name has, and
// "" for any other: the name is repeated in Markdown, where others are not plain.
func plainHost(s string) string {
	if s == "" || len(s) > 253 {
		return ""
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == ':':
		default:
			return ""
		}
	}
	return s
}
