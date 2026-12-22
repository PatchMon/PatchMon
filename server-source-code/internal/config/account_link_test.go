package config

import "testing"

func TestAccountLinkIsOffByDefault(t *testing.T) {
	for v, want := range map[string]bool{"": false, "off": false, "on": true} {
		c := &Config{AccountLink: v}
		if err := c.validateAccountLink(); err != nil || c.AccountLinkEnabled() != want {
			t.Errorf("ACCOUNT_LINK=%q: enabled %v, err %v", v, c.AccountLinkEnabled(), err)
		}
	}
	if (&Config{AccountLink: "true"}).validateAccountLink() == nil {
		t.Error("an unknown value must be refused")
	}
	var none *Config
	if none.AccountLinkEnabled() {
		t.Error("nil config enabled the account link")
	}
}

func TestAccountLinkURL(t *testing.T) {
	for v, ok := range map[string]bool{
		"": true, "https://portal.example.test": true, "https://portal.example.test/": true, "https://portal.example.test:8443": true,
		"http://portal.example.test": false, "https://portal.example.test/api": false, "https://u:p@portal.example.test": false,
		"https://portal.example.test?x=1": false, "portal.example.test": false,
	} {
		if err := (&Config{AccountLinkURL: v}).validateAccountLink(); (err == nil) != ok {
			t.Errorf("%q: err %v, want ok=%v", v, err, ok)
		}
	}
	c := &Config{PortalHandoffURL: "https://dev.example.test/patchmon/handoff"}
	if got := c.AccountLinkBaseURL(); got != "https://dev.example.test" {
		t.Errorf("base = %q", got)
	}
	c.AccountLinkURL = "https://stub.example.test/"
	if got := c.AccountLinkBaseURL(); got != "https://stub.example.test" {
		t.Errorf("override = %q", got)
	}
}
