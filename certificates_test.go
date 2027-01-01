package main

import (
	"strings"
	"testing"
)

func TestCertClue(t *testing.T) {
	const untrusted, expired = "does not trust the server's certificate", "has expired, or the clock"
	for output, want := range map[string]string{
		"curl: (60) SSL certificate problem: unable to get local issuer certificate":                         untrusted,
		"x509: certificate signed by unknown authority":                                                      untrusted,
		"[SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: unable to get local issuer certificate": untrusted,
		"curl: (60) SSL certificate problem: certificate has expired":                                        expired,
		"x509: certificate has expired or is not yet valid":                                                  expired,
		"[SSL: CERTIFICATE_VERIFY_FAILED] certificate verify failed: certificate has expired":                expired,
		"certificate.pem: No such file or directory":                                                         "",
	} {
		got := errorClue(output)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
		if strings.Contains(got, "-k") || strings.Contains(got, "insecure") {
			t.Errorf("%q: suggests switching the check off: %q", output, got)
		}
	}
}
