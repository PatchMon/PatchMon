package config

import (
	"crypto/ed25519"
	"fmt"
	"net/url"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/portalhandoff"
)

// PortalHandoffConfigured reports whether the portal hand-off variables are set; Validate has checked them.
func (c *Config) PortalHandoffConfigured() bool {
	return c.PortalHandoffPublicKeys != "" && c.PortalHandoffIssuer != "" && c.PortalHandoffURL != ""
}

// PortalHandoffKeys returns the pinned public keys by key id, or nil when the hand-off is not configured.
func (c *Config) PortalHandoffKeys() map[string]ed25519.PublicKey {
	if !c.PortalHandoffConfigured() {
		return nil
	}
	keys, err := portalhandoff.ParsePublicKeys(c.PortalHandoffPublicKeys)
	if err != nil {
		return nil
	}
	return keys
}

func (c *Config) validatePortalHandoff() error {
	if c.PortalHandoffPublicKeys == "" && c.PortalHandoffIssuer == "" && c.PortalHandoffURL == "" {
		return nil
	}
	if !c.PortalHandoffConfigured() {
		return fmt.Errorf("PORTAL_HANDOFF_PUBLIC_KEYS, PORTAL_HANDOFF_ISSUER and PORTAL_HANDOFF_URL must be set together")
	}
	if c.OidcDisableLocalAuth {
		return fmt.Errorf("OIDC_DISABLE_LOCAL_AUTH=true and the PORTAL_HANDOFF_* settings exclude each other: remove one of them")
	}
	if _, err := portalhandoff.ParsePublicKeys(c.PortalHandoffPublicKeys); err != nil {
		return fmt.Errorf("PORTAL_HANDOFF_PUBLIC_KEYS: %w", err)
	}
	u, err := url.Parse(c.PortalHandoffURL)
	httpsOrDev := err == nil && (u.Scheme == "https" || (u.Scheme == "http" && c.Env != "production"))
	if !httpsOrDev || u.Host == "" || u.User != nil || u.Fragment != "" || u.Query().Has("ctx") || u.Query().Has("state") {
		return fmt.Errorf("PORTAL_HANDOFF_URL must be an absolute https URL without credentials, a fragment, or ctx and state parameters")
	}
	return nil
}
