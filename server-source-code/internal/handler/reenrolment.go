package handler

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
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
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), buildReenrolmentEvent(host, req, effectiveRequestHost(r)))
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

var macOSUsernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func effectiveRequestHost(r *http.Request) string {
	if h := hostctx.TenantHostKey(r.Context()); h != "" {
		return h
	}
	if h := hostFromRequest(r); h != "" {
		return h
	}
	return r.Host
}

// sharesParentDomain reports whether serverHost sits under requestHost's parent domain,
// so a move between contexts of one deployment does not name the other context.
func sharesParentDomain(serverHost, requestHost string) bool {
	strip := func(h string) string {
		h = strings.ToLower(strings.TrimSuffix(h, "."))
		if host, _, err := net.SplitHostPort(h); err == nil {
			return host
		}
		return h
	}
	server, request := strip(serverHost), strip(requestHost)
	if server == "" || request == "" || net.ParseIP(request) != nil {
		return false
	}
	_, parent, ok := strings.Cut(request, ".")
	if !ok || !strings.Contains(parent, ".") {
		return false
	}
	return server == parent || strings.HasSuffix(server, "."+parent)
}

func buildReenrolmentEvent(host *models.Host, req reenrolmentNotice, requestHost string) notifications.Event {
	server := serverOrigin(req.NewServerURL)
	destination := "an unknown server"
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		if sharesParentDomain(u.Host, requestHost) {
			server = ""
			destination = "another PatchMon server"
		} else {
			destination = u.Host
		}
	}
	user := cleanNoticeField(req.MacOSUser, 64)
	if !macOSUsernamePattern.MatchString(user) {
		user = ""
	}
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
		Message:       fmt.Sprintf("Re-enrolled to %s by %s", destination, byUser),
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
