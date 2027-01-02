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

func TestAccountLinkURLIsRefusedInProduction(t *testing.T) {
	for env, ok := range map[string]bool{"production": false, "development": true, "test": true} {
		for _, mode := range []string{"", "on"} {
			if err := (&Config{Env: env, AccountLink: mode, AccountLinkURL: "https://stub.example.test"}).validateAccountLink(); (err == nil) != ok {
				t.Errorf("%s, ACCOUNT_LINK=%q: %v", env, mode, err)
			}
		}
	}
}

func TestAccountLinkNeverFallsBackToTheProductionPortal(t *testing.T) {
	const plain = "http://portal.lab.test/patchmon/handoff"
	for name, c := range map[string]struct {
		cfg Config
		ok  bool
	}{
		"on":              {Config{AccountLink: "on", PortalHandoffURL: plain}, false},
		"off":             {Config{PortalHandoffURL: plain}, true},
		"on, own portal":  {Config{AccountLink: "on", PortalHandoffURL: plain, AccountLinkURL: "https://portal.lab.test"}, true},
		"on, https":       {Config{AccountLink: "on", PortalHandoffURL: "https://portal.lab.test/patchmon/handoff"}, true},
		"on, no hand-off": {Config{AccountLink: "on"}, true},
	} {
		c.cfg.Env = "development"
		if err := c.cfg.validateAccountLink(); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAccountLinkPortalLinksNeedBothSwitches(t *testing.T) {
	for _, tc := range []struct {
		link, portal string
		want         bool
	}{{"", "", false}, {"on", "", false}, {"on", "off", false}, {"", "on", false}, {"off", "on", false}, {"on", "on", true}} {
		c := &Config{AccountLink: tc.link, AccountLinkPortalLinks: tc.portal}
		if err := c.validateAccountLink(); err != nil || c.AccountLinkPortalLinksEnabled() != tc.want {
			t.Errorf("%+v: %v, %v", tc, c.AccountLinkPortalLinksEnabled(), err)
		}
	}
	if (&Config{AccountLink: "on", AccountLinkPortalLinks: "yes"}).validateAccountLink() == nil {
		t.Error("an unknown value must be refused")
	}
	t.Setenv("ACCOUNT_LINK", "on")
	t.Setenv("ACCOUNT_LINK_PORTAL_LINKS", " ON ")
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", "postgresql://u:p@127.0.0.1:1/x")
	t.Setenv("JWT_SECRET", "config-test-secret-0123456789abcdef")
	c, err := Load()
	if err != nil || !c.AccountLinkPortalLinksEnabled() {
		t.Errorf("from the environment: %v", err)
	}
}

func TestJoiningNeedsTheAccountLink(t *testing.T) {
	for _, tc := range []struct {
		link, joining string
		on, ok        bool
	}{
		{"on", "on", true, true}, {"on", "", false, true}, {"on", "off", false, true}, {"off", "on", false, true}, {"", "on", false, true}, {"on", "yes", false, false},
	} {
		c := &Config{AccountLink: tc.link, AccountLinkJoining: tc.joining}
		if err := c.validateAccountLink(); (err == nil) != tc.ok || c.AccountLinkJoiningEnabled() != tc.on {
			t.Errorf("%+v: enabled %v, err %v", tc, c.AccountLinkJoiningEnabled(), err)
		}
	}
}
