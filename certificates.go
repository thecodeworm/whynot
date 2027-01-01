package main

import "regexp"

var (
	certExpired   = regexp.MustCompile(`(?i)\bcertificate has expired\b`)
	certUntrusted = regexp.MustCompile(`unable to get local issuer certificate|x509: certificate signed by unknown authority`)
)

// certClue explains a failed certificate check. It never suggests switching the
// check off.
func certClue(output string) string {
	switch {
	case certExpired.MatchString(output):
		return "the certificate has expired, or the clock of this machine is wrong."
	case certUntrusted.MatchString(output):
		return "this machine does not trust the server's certificate. Small containers often lack the `ca-certificates` package."
	}
	return ""
}
