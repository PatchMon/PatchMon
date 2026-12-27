// SPDX-License-Identifier: LicenseRef-PatchMon-Enterprise

package config

func (c *Config) isWorkspace() bool { return c != nil && c.workspace }

// ForWorkspace is c as the workspace at origin sees it. Sign-in, time zone and addresses are its own: no OIDC_* setting counts except
// OIDC_SESSION_TTL, TZ and TIMEZONE do not count, and nothing leads back to CORS_ORIGIN.
func (c *Config) ForWorkspace(origin string) *Config {
	out := *c
	out.workspace = true
	out.Timezone = "UTC"
	out.CORSOrigin, out.OidcPostLogoutURI = origin, origin+"/login"
	out.OidcEnabled, out.OidcAutoCreateUsers, out.OidcDisableLocalAuth, out.OidcSyncRoles, out.OidcTrustUnverifiedEmail = false, false, false, false, false
	out.OidcIssuerURL, out.OidcClientID, out.OidcClientSecret, out.OidcRedirectURI = "", "", "", ""
	out.OidcAdminGroup, out.OidcSuperadminGroup, out.OidcHostManagerGroup, out.OidcReadonlyGroup, out.OidcUserGroup = "", "", "", "", ""
	out.OidcScopes, out.OidcDefaultRole, out.OidcButtonText, out.OidcEnforceHTTPS = "openid email profile groups", "user", "Login with SSO", true
	return &out
}
