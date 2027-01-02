package mcpserver

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestMCPAcceptsAccessTokensOnly(t *testing.T) {
	f := newFixture(t)
	p := f.pair()
	if out := f.call(p.Access, "list_hosts"); out.Code != http.StatusOK {
		t.Fatalf("access token: %d %s", out.Code, out.Body.String())
	}
	invalid := f.call("ory_at_"+strings.Repeat("a", 43)+"."+strings.Repeat("b", 43), "list_hosts")
	if invalid.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token: %d %s", invalid.Code, invalid.Body.String())
	}
	out := f.call(p.Refresh, "list_hosts")
	if out.Code != invalid.Code || out.Body.String() != invalid.Body.String() || out.Header().Get("WWW-Authenticate") != invalid.Header().Get("WWW-Authenticate") {
		t.Fatalf("refresh token: %d %q %q, want %d %q %q", out.Code, out.Header().Get("WWW-Authenticate"), out.Body.String(), invalid.Code, invalid.Header().Get("WWW-Authenticate"), invalid.Body.String())
	}
	if out := f.call(p.Access, "list_hosts"); out.Code != http.StatusOK {
		t.Fatalf("access token after refused refresh token: %d %s", out.Code, out.Body.String())
	}
	if out := f.refresh(p.Refresh, nil); out.Code != http.StatusOK {
		t.Fatalf("refresh after refused bearer use: %d %s", out.Code, out.Body.String())
	}
}

func TestMCPRefreshShapedBearerOutageIsUnavailable(t *testing.T) {
	s, err := New(Config{Issuer: "http://localhost:3000", Secret: []byte(strings.Repeat("s", 32))}, pgtest.Failing(errors.New("failed to connect to `host=database`: dial tcp: connect: connection refused")), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, Endpoint, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer ory_rt_abc.def")
	rec := httptest.NewRecorder()
	s.MCP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status = %d, Retry-After %q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
}
