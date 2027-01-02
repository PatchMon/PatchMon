package middleware

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// RequireSameOrigin refuses a request whose Origin, else Referer, names neither the request's host nor a
// listed CORS origin; SameSite treats sibling subdomains as one site. No header at all passes.
func RequireSameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			WriteOriginMismatch(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// WriteOriginMismatch answers a request that SameOrigin refuses.
func WriteOriginMismatch(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "Request origin does not match this server. Add the URL you use to reach PatchMon to CORS_ORIGIN.", "code": "origin_mismatch"})
}

func changesState(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return false
	}
	return true
}

// SameOrigin reports whether the request's Origin, else Referer, is the app's own origin, as RequireSameOrigin checks.
func SameOrigin(r *http.Request) bool {
	return sameOrigin(r)
}

func sameOrigin(r *http.Request) bool {
	source := r.Header.Get("Origin")
	if source == "null" && r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		return true
	}
	if source == "" {
		source = r.Header.Get("Referer")
		if source == "" {
			return true
		}
	}
	u, err := url.Parse(source)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := forwardedHost(r)
	if host == "" {
		host = r.Host
	}
	if host != "" && strings.EqualFold(u.Hostname(), hostnameOf(strings.ToLower(host))) {
		return true
	}
	return corsListsOrigin(r, u.Scheme+"://"+u.Host)
}
