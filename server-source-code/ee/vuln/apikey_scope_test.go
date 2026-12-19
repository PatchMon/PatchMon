//go:build !eedev

package vuln

import (
	"errors"
	"testing"
)

func TestReleaseBuildKeepsTheAPIKeyOffNamedContexts(t *testing.T) {
	c := &cveapiClient{base: "https://cve.example.test", apiKey: "dev-key"}
	if _, err := c.credential("", "acme.example.test"); !errors.Is(err, errNoCredentials) {
		t.Fatalf("named context without a licence: %v, want errNoCredentials", err)
	}
	cred, err := c.credential("", "")
	if err != nil || cred.header != "Bearer dev-key" {
		t.Fatalf("single server: %+v %v", cred, err)
	}
	cred, err = c.credential("doc", "acme.example.test")
	if err != nil || cred.header != "PMLIC doc" || !cred.licence {
		t.Fatalf("named context with a licence: %+v %v", cred, err)
	}
}
