//go:build eedev

package vuln

import "testing"

func TestDevBuildLetsANamedContextUseTheAPIKey(t *testing.T) {
	c := &cveapiClient{base: "https://cve.example.test", apiKey: "dev-key"}
	cred, err := c.credential("", "acme.example.test")
	if err != nil || cred.header != "Bearer dev-key" || cred.licence {
		t.Fatalf("named context in a dev build: %+v %v", cred, err)
	}
	cred, err = c.credential("doc", "acme.example.test")
	if err != nil || cred.header != "PMLIC doc" {
		t.Fatalf("a licence still wins: %+v %v", cred, err)
	}
}
