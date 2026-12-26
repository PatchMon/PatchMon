package context

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	healthPath             = "/health"
	upgradingRetryAfter    = 15 * time.Second
	upgradingText          = "This workspace is being upgraded and will be back shortly."
	requestUpgradeWait     = 3 * time.Second
	platformUpgradeWait    = 25 * time.Second
	agentResultUpgradeWait = 35 * time.Second
)

// Agents up to 2.1.8 send these once and try again only when the connection fails, which their own 30 second limit
// causes. A 503 would lose the result, so the wait must stay above 30 seconds.
var agentResult = regexp.MustCompile(`^/api/[^/]+/(patching/runs/[^/]+/(output|items)|compliance/scans|hosts/integration-status)$`)

func requestPatience(r *http.Request) patience {
	if p, ok := r.Context().Value(patienceKey{}).(patience); ok {
		return p
	}
	if r.Method == http.MethodPost && agentResult.MatchString(r.URL.Path) {
		return patience{running: agentResultUpgradeWait, queued: agentResultUpgradeWait, rank: rankResult}
	}
	return patience{running: requestUpgradeWait, rank: rankRequest}
}

// PlatformRequest marks requests of the platform itself: they wait for a context's upgrade, and it goes first. Put it
// after the platform's authentication and before Middleware.
func PlatformRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(withPatience(r.Context(), patience{running: platformUpgradeWait, queued: platformUpgradeWait, rank: rankResult})))
	})
}

const upgradingPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="15"><title>Upgrade in progress</title>
<style>body{font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:100vh;margin:0;background:#f8fafc;color:#0f172a}
main{text-align:center;padding:2rem}@media(prefers-color-scheme:dark){body{background:#0f172a;color:#f8fafc}}</style></head>
<body><main><h1>Upgrade in progress</h1><p>` + upgradingText + `</p><p>This page reloads by itself.</p></main></body></html>
`

func writeUpgrading(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", strconv.Itoa(int(upgradingRetryAfter.Seconds())))
	w.Header().Set("Cache-Control", "no-store")
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.Contains(r.Header.Get("Accept"), "text/html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(upgradingPage))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": upgradingText, "code": "upgrading"})
}
