package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

const (
	guestsPageLimit = 500
	pickerPageLimit = 200
)

type agentOnlineSource interface {
	IsConnected(apiID string) bool
	Get(apiID string) agentregistry.ConnectionInfo
}

// HypervisorsHandler serves guest lists and the links between hosts and guests.
type HypervisorsHandler struct {
	links       *store.HypervisorsStore
	hosts       *store.HostsStore
	permissions *store.PermissionsStore
	agents      agentOnlineSource
	now         func() time.Time
	jobs        *store.GuestSnapshotsStore
	queue       *asynq.Client
}

// NewHypervisorsHandler creates a hypervisors handler.
func NewHypervisorsHandler(links *store.HypervisorsStore, hosts *store.HostsStore, permissions *store.PermissionsStore, agents *agentregistry.Registry) *HypervisorsHandler {
	h := &HypervisorsHandler{links: links, hosts: hosts, permissions: permissions, now: time.Now}
	if agents != nil {
		h.agents = agents
	}
	return h
}

// ReceiveInventory handles POST /hosts/guests: a node's own guest list.
func (h *HypervisorsHandler) ReceiveInventory(w http.ResponseWriter, r *http.Request) {
	apiID, apiKey := r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		Error(w, http.StatusUnauthorized, "API ID and Key required")
		return
	}
	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}
	refuse := func(status int, message string) {
		JSON(w, status, map[string]string{"error": message, "code": hypervisor.CodeInvalidInventory})
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hypervisor.MaxInventoryBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			refuse(http.StatusRequestEntityTooLarge, "The guest list is larger than 1 MiB")
			return
		}
		refuse(http.StatusBadRequest, "The guest list could not be read")
		return
	}
	inv, err := hypervisor.ParseInventory(raw)
	if errors.Is(err, hypervisor.ErrTooManyGuests) {
		refuse(http.StatusRequestEntityTooLarge, "The guest list has more than 2,000 guests")
		return
	}
	if err != nil {
		slog.Warn("hypervisor: guest list refused", "host_id", host.ID, "error", err)
		refuse(http.StatusBadRequest, "The guest list is not valid")
		return
	}
	if err := h.links.SaveInventory(r.Context(), host.ID, inv, h.now().UTC()); err != nil {
		slog.Error("hypervisor: could not store the guest list", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to store the guest list")
		return
	}
	JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *HypervisorsHandler) loadHost(w http.ResponseWriter, r *http.Request) *models.Host {
	host, err := h.hosts.GetByID(r.Context(), chi.URLParam(r, "hostId"))
	if authfail.Outage(err) {
		slog.Error("hypervisor: host lookup failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load the host")
		return nil
	}
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return nil
	}
	return host
}

type linkNode struct {
	store.GuestNode
	Online     bool      `json:"online"`
	ReportedAt time.Time `json:"reported_at"`
}

type linkCandidate struct {
	store.GuestRef
	Node store.GuestNode `json:"node"`
}

type linkResponse struct {
	State       string          `json:"state"`
	Node        *linkNode       `json:"node"`
	Guest       *store.GuestRef `json:"guest"`
	Method      *string         `json:"method"`
	Trust       *string         `json:"trust"`
	VerifiedBy  *string         `json:"verified_by"`
	VerifiedAt  *time.Time      `json:"verified_at"`
	Problem     *string         `json:"problem"`
	Candidates  []linkCandidate `json:"candidates"`
	ProblemCode *string         `json:"problem_code"`
	Verifying   bool            `json:"verifying"`
	CanVerify   bool            `json:"can_verify"`
	CanConfirm  bool            `json:"can_confirm"`
}

func (h *HypervisorsHandler) online(ctx context.Context, apiID string) bool {
	return h.agents != nil && h.agents.IsConnected(apiID) && h.agents.Get(apiID).Scope == hostctx.TenantHostKey(ctx)
}

func (h *HypervisorsHandler) writeLink(w http.ResponseWriter, r *http.Request, hostID string) {
	v, err := h.links.GetLink(r.Context(), hostID)
	if err != nil {
		slog.Error("hypervisor: could not load the link", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load the hypervisor link")
		return
	}
	out := linkResponse{State: "none", Candidates: []linkCandidate{}}
	switch {
	case v.Link == nil:
	case v.Link.Unlinked:
		out.State = "unlinked"
	case v.Guest != nil:
		out.State = "linked"
		out.Node = &linkNode{GuestNode: v.Guest.Node, Online: h.online(r.Context(), v.Guest.NodeAPIID), ReportedAt: v.Guest.ReportedAt}
		out.Guest = &v.Guest.GuestRef
		out.Method, out.Trust, out.Problem = v.Link.Method, &v.Link.Trust, v.Link.Problem
		out.VerifiedBy, out.VerifiedAt = v.Link.VerifiedBy, v.Link.VerifiedAt
		if h.jobs != nil {
			st, err := h.jobs.VerifyState(r.Context(), hostID)
			if err != nil {
				slog.Error("hypervisor: could not load the verification", "host_id", hostID, "error", err)
				Error(w, http.StatusInternalServerError, "Failed to load the hypervisor link")
				return
			}
			out.CanVerify, out.CanConfirm, out.Verifying = st.CanVerify, st.CanConfirm, st.Verifying
			if st.ProblemCode != "" {
				out.ProblemCode = &st.ProblemCode
			}
		}
	case v.Link.Problem != nil && *v.Link.Problem == hypervisor.ProblemAmbiguous:
		out.State, out.Problem = "ambiguous", v.Link.Problem
		for _, c := range v.Candidates {
			out.Candidates = append(out.Candidates, linkCandidate{GuestRef: c.GuestRef, Node: c.Node})
		}
	default:
		out.Problem = v.Link.Problem
	}
	JSON(w, http.StatusOK, out)
}

// GetLink handles GET /hosts/{hostId}/hypervisor-link.
func (h *HypervisorsHandler) GetLink(w http.ResponseWriter, r *http.Request) {
	if host := h.loadHost(w, r); host != nil {
		h.writeLink(w, r, host.ID)
	}
}

func linkAudit(r *http.Request) store.AuditEntry {
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	return newAuditEntry(r, "", actor, "", true, nil)
}

// PutLink handles PUT /hosts/{hostId}/hypervisor-link.
func (h *HypervisorsHandler) PutLink(w http.ResponseWriter, r *http.Request) {
	host := h.loadHost(w, r)
	if host == nil {
		return
	}
	var body struct {
		GuestID string `json:"guest_id"`
	}
	if err := decodeJSON(r, &body); err != nil || body.GuestID == "" {
		Error(w, http.StatusBadRequest, "guest_id is required")
		return
	}
	err := h.links.SetLink(r.Context(), host.ID, body.GuestID, linkAudit(r), h.now().UTC())
	var linked *store.GuestLinkedError
	switch {
	case errors.As(err, &linked):
		out := map[string]any{"error": linked.IDLabel + " " + linked.ExternalID + " is already linked to another host.", "code": "guest_already_linked"}
		if h.mayViewHosts(r) {
			out["host"] = store.LinkedHost{ID: linked.HostID, Name: linked.HostName}
		}
		JSON(w, http.StatusConflict, out)
	case errors.Is(err, store.ErrGuestNotFound):
		Error(w, http.StatusNotFound, "Guest not found")
	case errors.Is(err, store.ErrGuestOnOwnHost):
		Error(w, http.StatusBadRequest, "A host cannot be linked to a guest it runs itself")
	default:
		h.writeChanged(w, r, host.ID, err)
	}
}

// DeleteLink handles DELETE /hosts/{hostId}/hypervisor-link.
func (h *HypervisorsHandler) DeleteLink(w http.ResponseWriter, r *http.Request) {
	if host := h.loadHost(w, r); host != nil {
		h.writeChanged(w, r, host.ID, h.links.RemoveLink(r.Context(), host.ID, linkAudit(r), h.now().UTC()))
	}
}

// DetectLink handles POST /hosts/{hostId}/hypervisor-link/detect.
func (h *HypervisorsHandler) DetectLink(w http.ResponseWriter, r *http.Request) {
	if host := h.loadHost(w, r); host != nil {
		h.writeChanged(w, r, host.ID, h.links.DetectLink(r.Context(), host.ID, linkAudit(r), h.now().UTC()))
	}
}

func (h *HypervisorsHandler) writeChanged(w http.ResponseWriter, r *http.Request, hostID string, err error) {
	if err != nil {
		slog.Error("hypervisor: could not change the link", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to change the hypervisor link")
		return
	}
	h.writeLink(w, r, hostID)
}

func (h *HypervisorsHandler) mayViewHosts(r *http.Request) bool {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if role == "" || h.permissions == nil {
		return false
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	return err == nil && middleware.HasPermission(p, "can_view_hosts")
}

// ListGuests handles GET /hosts/{hostId}/guests.
func (h *HypervisorsHandler) ListGuests(w http.ResponseWriter, r *http.Request) {
	host := h.loadHost(w, r)
	if host == nil {
		return
	}
	filter := r.URL.Query().Get("filter")
	switch filter {
	case "":
		filter = "all"
	case "all", "with", "without":
	default:
		Error(w, http.StatusBadRequest, "filter must be all, with or without")
		return
	}
	search, ok := guestSearch(w, r)
	if !ok {
		return
	}
	out, err := h.links.ListNodeGuests(r.Context(), host.ID, filter, search, pageLimit(r, guestsPageLimit), clampOffset(parseIntQuery(r, "offset", 0)))
	if err != nil {
		slog.Error("hypervisor: could not list guests", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load guests")
		return
	}
	JSON(w, http.StatusOK, out)
}

// PickerGuests handles GET /hypervisor-guests.
func (h *HypervisorsHandler) PickerGuests(w http.ResponseWriter, r *http.Request) {
	search, ok := guestSearch(w, r)
	if !ok {
		return
	}
	guests, total, err := h.links.ListPickerGuests(r.Context(), search, r.URL.Query().Get("unlinked") == "true", pageLimit(r, pickerPageLimit))
	if err != nil {
		slog.Error("hypervisor: could not list guests to pick from", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load guests")
		return
	}
	if !h.mayViewHosts(r) {
		for i := range guests {
			if guests[i].Host != nil {
				guests[i].Host.Name = ""
			}
		}
	}
	JSON(w, http.StatusOK, map[string]any{"total": total, "guests": guests})
}

func guestSearch(w http.ResponseWriter, r *http.Request) (string, bool) {
	s := truncateUTF8(strings.TrimSpace(r.URL.Query().Get("search")), 200)
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		Error(w, http.StatusBadRequest, "Invalid search text")
		return "", false
	}
	return escapeLikePattern(s), true
}

func pageLimit(r *http.Request, highest int) int {
	return min(parseIntQuery(r, "limit", 100), highest)
}

// WithHypervisorLinks lets a host report update the host's hypervisor link.
func (h *InstallHandler) WithHypervisorLinks(s *store.HypervisorsStore) *InstallHandler {
	h.hvLinks = s
	return h
}

func (h *InstallHandler) matchHypervisorGuest(ctx context.Context, before *models.Host, payload *store.ReportPayload, sections store.ReportSections) {
	if h.hvLinks == nil {
		return
	}
	var interfaces []byte
	if sections.Interfaces {
		interfaces = payload.NetworkInterfaces
	}
	if err := h.hvLinks.MatchAfterReport(ctx, before, payload.MachineID, interfaces, time.Now().UTC()); err != nil {
		slog.Warn("hypervisor: matching after a report failed", "host_id", before.ID, logref.AgentKey, logref.Agent(before.ApiID), "error", err)
	}
}
