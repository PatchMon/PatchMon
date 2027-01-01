package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ory/fosite"
)

type rpcCall struct {
	Method string `json:"method"`
	Params struct {
		Name string `json:"name"`
	} `json:"params"`
}

const maxBatchCalls = 10

func parseCalls(body []byte) []rpcCall {
	body = bytes.TrimSpace(body)
	var calls []rpcCall
	if len(body) > 0 && body[0] == '[' {
		if json.Unmarshal(body, &calls) != nil {
			return nil
		}
		return calls
	}
	var one rpcCall
	if json.Unmarshal(body, &one) != nil {
		return nil
	}
	return []rpcCall{one}
}

func batchSize(body []byte) int {
	var batch []json.RawMessage
	if json.Unmarshal(body, &batch) != nil {
		return 0
	}
	return len(batch)
}

func toolCalls(body []byte) []string {
	var names []string
	for _, c := range parseCalls(body) {
		if c.Method == "tools/call" {
			names = append(names, c.Params.Name)
		}
	}
	return names
}

func stepUpScopes(tools, granted []string, perms db.RolePermission, settings ContextSettings) []string {
	var needed []string
	for _, name := range tools {
		t, ok := findTool(name)
		if !ok || !t.permits(perms) {
			continue
		}
		missing := missingScopes(granted, t.scopes)
		if len(missing) == 0 {
			continue
		}
		if allowed, _ := grantableScopes(perms, settings, missing); len(allowed) != len(missing) {
			continue
		}
		needed = append(needed, t.scopes...)
	}
	if len(needed) == 0 {
		return nil
	}
	var out []string
	for _, scope := range scopes {
		if slices.Contains(needed, scope) || slices.Contains(granted, scope) {
			out = append(out, scope)
		}
	}
	return out
}

func (s *Server) MCP(w http.ResponseWriter, r *http.Request) {
	scheme, raw, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || raw == "" {
		s.challenge(w, r, false)
		return
	}
	if len(raw) > maxCredentialLength {
		s.challenge(w, r, true)
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	// IntrospectToken also resolves refresh tokens; the returned use is what restricts this to access tokens.
	use, ar, err := p.IntrospectToken(r.Context(), raw, fosite.AccessToken, &fosite.DefaultSession{})
	if ue := (unavailableError{}); errors.As(err, &ue) {
		unavailable(w, ue)
		return
	}
	if err != nil || use != fosite.AccessToken || !ar.GetGrantedAudience().Has(st.resource) {
		s.challenge(w, r, true)
		return
	}
	userID := ar.GetSession().GetSubject()
	granted := []string(ar.GetGrantedScopes())
	_, perms, err := userPermissions(r.Context(), st.q(r.Context()), userID)
	if ue := (unavailableError{}); errors.As(err, &ue) {
		unavailable(w, ue)
		return
	}
	if err != nil {
		s.challenge(w, r, true)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.issuer(r.Context()) {
		fail(w, 403, "invalid_origin")
		return
	}
	settings, err := s.contextSettings(r.Context())
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	body, ok := readCall(w, r)
	if !ok {
		return
	}
	// The SDK ignores what follows the first value, so the checks below must not see a body it would read differently.
	if len(body) > 0 && !json.Valid(body) {
		refuseCallWith(w, http.StatusBadRequest, body, "The request is not valid JSON")
		return
	}
	if batchSize(body) > maxBatchCalls {
		refuseCall(w, body, "The request holds too many calls: send at most 10 calls in one request")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if needed := stepUpScopes(toolCalls(body), granted, perms, settings); len(needed) > 0 {
		s.insufficientScope(w, r, needed)
		return
	}
	s.purge(r.Context())
	c := &caller{s: s, userID: userID, clientID: ar.GetClient().GetID(), grantID: ar.GetID(), resource: st.resource, granted: granted, settings: settings}
	server := c.newToolServer(perms)
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}).ServeHTTP(w, r)
}
func boolPtr(v bool) *bool { return &v }
