package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const hostReenrolledEvent = "host_reenrolled"

type reenrolmentNotice struct {
	NewServerURL string `json:"new_server_url"`
	SameServer   bool   `json:"same_server"`
	MacOSUser    string `json:"macos_user"`
	AgentVersion string `json:"agent_version"`
	Method       string `json:"method"`
}

// ReenrolmentNotice handles POST /api/v1/hosts/reenrolment-notice (agent API key auth).
func (h *HostsHandler) ReenrolmentNotice(w http.ResponseWriter, r *http.Request) {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}
	host, err := h.hosts.GetByApiID(r.Context(), apiID)
	if err != nil || host == nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}
	if ok, err := util.VerifyAPIKey(apiKey, host.ApiKey); err != nil || !ok {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}
	var req reenrolmentNotice
	if err := decodeJSON(r, &req); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), buildReenrolmentEvent(host, req))
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

func buildReenrolmentEvent(host *models.Host, req reenrolmentNotice) notifications.Event {
	server := serverOrigin(req.NewServerURL)
	serverHost := "an unknown server"
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		serverHost = u.Host
	}
	user := cleanNoticeField(req.MacOSUser, 64)
	byUser := user
	if byUser == "" {
		byUser = "an unknown user"
	}
	severity := "warning"
	if req.SameServer {
		severity = "informational"
	}
	return notifications.Event{
		Type:          hostReenrolledEvent,
		Severity:      severity,
		Title:         fmt.Sprintf("Host Re-enrolled - %s", host.FriendlyName),
		Message:       fmt.Sprintf("Re-enrolled to %s by %s", serverHost, byUser),
		ReferenceType: "host",
		ReferenceID:   host.ID,
		Metadata: map[string]interface{}{
			"host_id":       host.ID,
			"host_name":     host.FriendlyName,
			"new_server":    server,
			"same_server":   req.SameServer,
			"macos_user":    user,
			"agent_version": cleanNoticeField(req.AgentVersion, 64),
			"method":        cleanNoticeField(req.Method, 32),
		},
	}
}

// serverOrigin keeps only scheme and host, so credentials, paths and query strings are never stored.
func serverOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	host := cleanNoticeField(u.Host, 253)
	if host != u.Host {
		return ""
	}
	return u.Scheme + "://" + host
}

func cleanNoticeField(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if runes := []rune(s); len(runes) > maxRunes {
		s = string(runes[:maxRunes])
	}
	return s
}
