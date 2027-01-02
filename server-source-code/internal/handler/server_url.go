package handler

import (
	"net/http"
	"strings"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

const fallbackServerURL = "http://localhost:3001"

// The init migration seeds localhost:3000; the column default is localhost:3001.
func isUnsetServerURL(stored string) bool {
	switch strings.TrimRight(strings.TrimSpace(stored), "/") {
	case "", "http://localhost:3000", "http://localhost:3001":
		return true
	}
	return false
}

// EffectiveServerURL is the stored server URL, or the context's own public URL when a context
// request still has the unset default.
func EffectiveServerURL(r *http.Request, stored string) string {
	if isUnsetServerURL(stored) {
		if u := contextPublicURL(r); u != "" {
			return u
		}
	}
	if stored == "" {
		return fallbackServerURL
	}
	return stored
}

func contextPublicURL(r *http.Request) string {
	if r == nil {
		return ""
	}
	entry := hostctx.EntryFromContext(r.Context())
	if entry == nil {
		return ""
	}
	host := strings.TrimSpace(hostctx.RequestHost(r.Context()))
	if host == "" {
		host = strings.TrimSpace(entry.Host)
	}
	if host == "" {
		return ""
	}
	return middleware.RequestScheme(r) + "://" + strings.ToLower(host)
}
