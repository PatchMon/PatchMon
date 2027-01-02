package config

import (
	"fmt"
	"net/url"
	"strings"
)

const defaultClientPortalURL = "https://portal.patchmon.net"

// ClientPortalURL is the origin of PORTAL_HANDOFF_URL, so a dev or test server links to its own portal.
func (c *Config) ClientPortalURL() string {
	if c == nil || strings.TrimSpace(c.PortalHandoffURL) == "" {
		return defaultClientPortalURL
	}
	u, err := url.Parse(c.PortalHandoffURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return defaultClientPortalURL
	}
	return "https://" + u.Host
}

// AccountLinkEnabled reports the process-wide switch. It is never read from the database: on Cloud it covers every context.
func (c *Config) AccountLinkEnabled() bool {
	return c != nil && c.AccountLink == "on"
}

func (c *Config) AccountLinkPortalLinksEnabled() bool {
	return c.AccountLinkEnabled() && c.AccountLinkPortalLinks == "on"
}

// AccountLinkJoiningEnabled reports whether people may join for support with an emailed code. On its own it does nothing.
func (c *Config) AccountLinkJoiningEnabled() bool {
	return c.AccountLinkEnabled() && c.AccountLinkJoining == "on"
}

// AccountLinkBaseURL is the portal origin the account link calls; ACCOUNT_LINK_URL is for test servers.
func (c *Config) AccountLinkBaseURL() string {
	if c != nil && c.AccountLinkURL != "" {
		return strings.TrimRight(c.AccountLinkURL, "/")
	}
	return c.ClientPortalURL()
}

func (c *Config) validateAccountLink() error {
	switch c.AccountLink {
	case "", "off", "on":
	default:
		return fmt.Errorf("ACCOUNT_LINK must be on or off")
	}
	switch c.AccountLinkPortalLinks {
	case "", "off", "on":
	default:
		return fmt.Errorf("ACCOUNT_LINK_PORTAL_LINKS must be on or off")
	}
	switch c.AccountLinkJoining {
	case "", "off", "on":
	default:
		return fmt.Errorf("ACCOUNT_LINK_JOINING must be on or off")
	}
	if c.AccountLinkURL == "" {
		if u, err := url.Parse(c.PortalHandoffURL); c.AccountLinkEnabled() && c.PortalHandoffURL != "" && (err != nil || u.Scheme != "https") {
			return fmt.Errorf("ACCOUNT_LINK=on needs an https PORTAL_HANDOFF_URL, or ACCOUNT_LINK_URL set to your test portal")
		}
		return nil
	}
	if c.Env == "production" {
		return fmt.Errorf("ACCOUNT_LINK_URL is for test servers only: remove it when APP_ENV is production")
	}
	u, err := url.Parse(c.AccountLinkURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("ACCOUNT_LINK_URL must be an https origin without a path, credentials, a query or a fragment")
	}
	return nil
}
