package commands

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func dialStatus(t *testing.T, status int) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, `{"error":"Temporarily unavailable, try again shortly"}`, status)
	}))
	defer srv.Close()
	_, resp, err := newWSDialer(false).Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/agents/ws", nil)
	if err == nil {
		t.Fatal("dial succeeded against a server that refuses the upgrade")
	}
	return wsDialError(resp, err)
}

func TestWSDialErrorSeparatesOutageFromRejectedCredentials(t *testing.T) {
	unavailable := dialStatus(t, http.StatusServiceUnavailable).Error()
	if !strings.Contains(unavailable, "temporarily unavailable (HTTP 503)") || strings.Contains(unavailable, "credentials") {
		t.Errorf("503 handshake error = %q, want it reported as temporary, not as a credentials problem", unavailable)
	}
	rejected := dialStatus(t, http.StatusUnauthorized).Error()
	if !strings.Contains(rejected, "rejected the agent credentials (HTTP 401)") {
		t.Errorf("401 handshake error = %q, want it reported as rejected credentials", rejected)
	}
}

func TestWSDialErrorKeepsNetworkErrors(t *testing.T) {
	base := errors.New("dial tcp: connection refused")
	if got := wsDialError(nil, base); got != base {
		t.Errorf("wsDialError(nil, err) = %v, want err unchanged", got)
	}
}
