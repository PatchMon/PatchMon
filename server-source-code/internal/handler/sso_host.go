package handler

import (
	"net/http"
	"net/url"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// The target host must come from the registry entry, never from the request or the redirect URI.
func ssoStartRedirect(r *http.Request, redirectURI string) string {
	entry := hostctx.EntryFromContext(r.Context())
	if entry == nil || len(entry.Aliases) == 0 {
		return ""
	}
	requestHost := hostctx.RequestHost(r.Context())
	if requestHost == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(redirectURI))
	if err != nil || u.User != nil || u.Opaque != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	if u.Scheme == "http" && isSecureRequest(r) {
		return ""
	}
	if !defaultPort(u) || !entry.HasHostname(u.Hostname()) || hostctx.SameContextHost(u.Hostname(), requestHost) {
		return ""
	}
	target := strings.ToLower(u.Hostname())
	return (&url.URL{Scheme: u.Scheme, Host: target, Path: r.URL.Path, RawQuery: r.URL.RawQuery}).String()
}

func defaultPort(u *url.URL) bool {
	p := u.Port()
	return p == "" || (u.Scheme == "https" && p == "443") || (u.Scheme == "http" && p == "80")
}

func contextServesURL(r *http.Request, u *url.URL) bool {
	entry := hostctx.EntryFromContext(r.Context())
	return entry != nil && len(entry.Aliases) > 0 && defaultPort(u) && entry.HasHostname(u.Hostname())
}
