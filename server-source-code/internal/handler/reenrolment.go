package handler

import (
	"log/slog"
	"net/http"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// MacOSReenrolmentNotice is what an agent sends the server it leaves when it enrols elsewhere.
type MacOSReenrolmentNotice struct {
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
	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}
	var req MacOSReenrolmentNotice
	if err := decodeJSON(r, &req); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	for _, text := range []*string{&req.MacOSUser, &req.AgentVersion, &req.Method} {
		*text = store.CutText(*text, 255)
	}
	req.NewServerURL = store.CutText(req.NewServerURL, 2048)
	if h.notify != nil {
		if macOS.ReenrolmentEvent == nil {
			slog.Warn("re-enrolment notice: notification not sent, the macOS module is not registered", "host_id", host.ID)
		} else if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), macOS.ReenrolmentEvent(host, req, effectiveRequestHost(r)))
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

func effectiveRequestHost(r *http.Request) string {
	if h := hostctx.TenantHostKey(r.Context()); h != "" {
		return h
	}
	if h := hostctx.ProxyName(r); h != "" {
		return h
	}
	return r.Host
}
