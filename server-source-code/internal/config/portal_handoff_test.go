package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidatePortalHandoff(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	keys := "k1=" + base64.RawURLEncoding.EncodeToString(pub)
	base := func() *Config {
		return &Config{DatabaseURL: "postgres://x", JWTSecret: "s", Port: 3000, LogLevel: "info", Env: "production"}
	}

	if err := base().Validate(); err != nil {
		t.Fatalf("unset must be valid: %v", err)
	}
	ok := base()
	ok.PortalHandoffPublicKeys, ok.PortalHandoffIssuer, ok.PortalHandoffURL = keys, "https://portal.example.test", "https://portal.example.test/patchmon/handoff"
	if err := ok.Validate(); err != nil {
		t.Fatalf("complete config refused: %v", err)
	}
	if got := ok.PortalHandoffKeys(); len(got) != 1 || !got["k1"].Equal(pub) {
		t.Fatalf("keys %v", got)
	}
	selfHosted := base()
	selfHosted.OidcDisableLocalAuth = true
	if err := selfHosted.Validate(); err != nil {
		t.Fatalf("local sign-in off without the hand-off: %v", err)
	}
	both := *ok
	both.OidcDisableLocalAuth = true
	if err := both.Validate(); err == nil || err.Error() != "OIDC_DISABLE_LOCAL_AUTH=true and the PORTAL_HANDOFF_* settings exclude each other: remove one of them" {
		t.Fatalf("local sign-in off with the hand-off: %v", err)
	}
	if base().PortalHandoffKeys() != nil {
		t.Fatal("keys returned while unconfigured")
	}

	cases := map[string]func(c *Config){
		"keys only":            func(c *Config) { c.PortalHandoffIssuer, c.PortalHandoffURL = "", "" },
		"no url":               func(c *Config) { c.PortalHandoffURL = "" },
		"bad key":              func(c *Config) { c.PortalHandoffPublicKeys = "k1=AAAA" },
		"http in production":   func(c *Config) { c.PortalHandoffURL = "http://portal.example.test/h" },
		"relative url":         func(c *Config) { c.PortalHandoffURL = "/patchmon/handoff" },
		"credentials in url":   func(c *Config) { c.PortalHandoffURL = "https://u:p@portal.example.test/h" },
		"fragment":             func(c *Config) { c.PortalHandoffURL = "https://portal.example.test/h#x" },
		"state already in url": func(c *Config) { c.PortalHandoffURL = "https://portal.example.test/h?state=x" },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			c := base()
			c.PortalHandoffPublicKeys, c.PortalHandoffIssuer, c.PortalHandoffURL = keys, "https://portal.example.test", "https://portal.example.test/h"
			mut(c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), "PORTAL_HANDOFF") {
				t.Fatalf("err %v", err)
			}
		})
	}

	dev := base()
	dev.Env = "development"
	dev.PortalHandoffPublicKeys, dev.PortalHandoffIssuer, dev.PortalHandoffURL = keys, "iss", "http://127.0.0.1:8000/patchmon/handoff"
	if err := dev.Validate(); err != nil {
		t.Fatalf("http outside production: %v", err)
	}
}
