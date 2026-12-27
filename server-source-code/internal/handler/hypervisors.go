package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

const (
	guestsPageLimit = 500
	pickerPageLimit = 200
)

// inventoryReadLimit keeps a slow node from holding a place that others wait for.
var inventoryReadLimit = 10 * time.Second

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
	matcher     *HypervisorMatcher
}

// NewHypervisorsHandler creates a hypervisors handler.
func NewHypervisorsHandler(links *store.HypervisorsStore, hosts *store.HostsStore, permissions *store.PermissionsStore, agents *agentregistry.Registry) *HypervisorsHandler {
	h := &HypervisorsHandler{links: links, hosts: hosts, permissions: permissions, now: time.Now, matcher: NewHypervisorMatcher(links, nil, nil)}
	if agents != nil {
		h.agents = agents
	}
	return h
}

// arrivingBody ends a body that has not arrived by its deadline. A pause between two reads, in which the server waits for memory,
// does not count.
type arrivingBody struct {
	io.ReadCloser
	conn     *http.ResponseController
	last     time.Time
	deadline time.Time
}

func newArrivingBody(w http.ResponseWriter, body io.ReadCloser, limit time.Duration) *arrivingBody {
	now := time.Now()
	b := &arrivingBody{body, http.NewResponseController(w), now, now.Add(limit)}
	_ = b.conn.SetReadDeadline(b.deadline)
	return b
}

func (b *arrivingBody) Read(p []byte) (int, error) {
	if pause := time.Since(b.last); pause > 100*time.Millisecond {
		b.deadline = b.deadline.Add(pause)
		_ = b.conn.SetReadDeadline(b.deadline)
	}
	n, err := b.ReadCloser.Read(p)
	b.last = time.Now()
	if errors.Is(err, io.EOF) {
		_ = b.conn.SetReadDeadline(time.Time{})
	}
	return n, err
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
	leave, err := h.links.AdmitInventory(r.Context(), host.ID, h.now().UTC())
	if err != nil {
		h.inventoryFailed(w, host.ID, err)
		return
	}
	defer leave()
	r.Body = newArrivingBody(w, http.MaxBytesReader(w, r.Body, hypervisor.MaxInventoryBytes), inventoryReadLimit)
	var message hypervisor.InventoryMessage
	done, err := decodeAgentBody(r, hypervisor.InventoryShape, &message)
	defer done()
	var inv *hypervisor.Inventory
	if err == nil {
		inv, err = message.Accept()
	}
	var tooLarge *http.MaxBytesError
	var tooMany *jsonlimit.LimitError
	switch {
	case errors.Is(err, errServerBusy), errors.Is(err, os.ErrDeadlineExceeded):
		status, reason := agentBodyRefusal(w, errServerBusy)
		Error(w, status, reason)
		return
	case errors.As(err, &tooLarge):
		refuse(http.StatusRequestEntityTooLarge, "The guest list is larger than 1 MiB")
		return
	case errors.As(err, &tooMany) && tooMany.List == "guests":
		refuse(http.StatusRequestEntityTooLarge, "The guest list has more than 2,000 guests")
		return
	case errors.Is(err, hypervisor.ErrNotAHypervisor):
		match, err := h.links.ForgetNode(r.Context(), host.ID)
		if err != nil {
			h.inventoryFailed(w, host.ID, err)
			return
		}
		if match {
			h.matcher.Request(r.Context())
		}
		JSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	case err != nil:
		slog.Warn("hypervisor: guest list refused", "host_id", host.ID, "error", truncateUTF8(err.Error(), 200))
		refuse(http.StatusBadRequest, "The guest list is not valid")
		return
	}
	match, leftOut, err := h.links.SaveInventory(r.Context(), host.ID, inv, h.now().UTC())
	if err != nil {
		h.inventoryFailed(w, host.ID, err)
		return
	}
	if match {
		h.matcher.Request(r.Context())
	}
	if leftOut > 0 {
		slog.Warn("hypervisor: guests left out; there are too many", "host_id", host.ID, "left_out", leftOut, "max_mac_addresses_per_node", hypervisor.MaxNodeMACs, "max_guests", hypervisor.MaxContextGuests, "max_mac_addresses", hypervisor.MaxContextMACs)
		JSON(w, http.StatusOK, map[string]any{"ok": true, "left_out": leftOut, "code": hypervisor.CodeTooManyGuests,
			"message": "Not all guests were stored. One node can have 10,000 MAC addresses, and all nodes together 20,000 guests with 100,000 MAC addresses"})
		return
	}
	JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *HypervisorsHandler) inventoryFailed(w http.ResponseWriter, hostID string, err error) {
	switch {
	case errors.Is(err, store.ErrInventoryTooSoon):
		w.Header().Set("Retry-After", strconv.Itoa(int(hypervisor.MinInventoryGap/time.Second)))
		Error(w, http.StatusTooManyRequests, "The last guest list of this node came less than 10 seconds ago")
	case errors.Is(err, store.ErrMatchingBusy):
		w.Header().Set("Retry-After", "60")
		Error(w, http.StatusServiceUnavailable, "Too many guest lists are waiting. Try again later")
	default:
		slog.Error("hypervisor: could not store the guest list", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to store the guest list")
	}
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
	Node store.GuestNode   `json:"node"`
	Host *store.LinkedHost `json:"host"`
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
	Total       int             `json:"candidates_total"`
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
	out := linkResponse{State: "none", Candidates: []linkCandidate{}, Total: v.CandidatesTotal}
	if v.Link != nil && v.Link.Problem != nil && ((v.Link.GuestID == nil && v.Link.PinnedExternalID != nil) || (v.Guest != nil && v.Guest.Gone)) {
		gone := hypervisor.ProblemGone
		v.Link.Problem = &gone
	}
	names := h.mayViewHosts(r)
	for _, c := range v.Candidates {
		if !names {
			c.GuestRef, c.Node, c.Host = c.Unnamed(), c.Node.Unnamed(), unnamedHost(c.Host)
		}
		out.Candidates = append(out.Candidates, linkCandidate{GuestRef: c.GuestRef, Node: c.Node, Host: c.Host})
	}
	switch {
	case v.Link == nil:
	case v.Link.Unlinked:
		out.State = "unlinked"
	case v.Guest != nil:
		out.State = "linked"
		out.Node = &linkNode{GuestNode: v.Guest.Node, Online: h.online(r.Context(), v.Guest.NodeAPIID), ReportedAt: v.Guest.ReportedAt}
		out.Guest = &v.Guest.GuestRef
		if !names {
			*out.Guest, out.Node.GuestNode = out.Guest.Unnamed(), out.Node.Unnamed()
		}
		out.Method, out.Trust, out.Problem = v.Link.Method, &v.Link.Trust, v.Link.Problem
		out.VerifiedBy = v.Link.VerifiedBy
		if v.Link.Trust == hypervisor.TrustVerified {
			out.VerifiedAt = v.Link.VerifiedAt
		}
		if h.jobs != nil {
			st, err := h.jobs.VerifyState(r.Context(), hostID, h.now().UTC())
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
	if matchingBusy(w, err) {
		return
	}
	if err != nil {
		slog.Error("hypervisor: could not change the link", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to change the hypervisor link")
		return
	}
	h.writeLink(w, r, hostID)
}

func matchingBusy(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, store.ErrMatchingBusy) {
		return false
	}
	w.Header().Set("Retry-After", "10")
	Error(w, http.StatusServiceUnavailable, "PatchMon is still processing guest lists. Try again in a moment")
	return true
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
	hostID := r.URL.Query().Get("host_id")
	if !utf8.ValidString(hostID) || strings.ContainsRune(hostID, 0) {
		Error(w, http.StatusBadRequest, "Invalid host_id")
		return
	}
	names := h.mayViewHosts(r)
	guests, total, err := h.links.ListPickerGuests(r.Context(), search, hostID, names, r.URL.Query().Get("unlinked") == "true", pageLimit(r, pickerPageLimit))
	if err != nil {
		slog.Error("hypervisor: could not list guests to pick from", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load guests")
		return
	}
	if !names {
		for i := range guests {
			g := &guests[i]
			g.GuestRef, g.Node, g.Host = g.Unnamed(), g.Node.Unnamed(), unnamedHost(g.Host)
		}
	}
	JSON(w, http.StatusOK, map[string]any{"total": total, "guests": guests})
}

// unnamedHost still says that a host holds the guest, but not which.
func unnamedHost(h *store.LinkedHost) *store.LinkedHost {
	if h == nil {
		return nil
	}
	return &store.LinkedHost{}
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
func (h *InstallHandler) WithHypervisorLinks(s *store.HypervisorsStore, m *HypervisorMatcher) *InstallHandler {
	h.hvLinks, h.hvMatcher = s, m
	return h
}

func reportsInterfaces(payload *store.ReportPayload, sections store.ReportSections) bool {
	return sections.Interfaces && len(payload.NetworkInterfaces) > 0
}

func (h *InstallHandler) interfacesBefore(ctx context.Context, hostID string, payload *store.ReportPayload, sections store.ReportSections) store.ReportedInterfaces {
	if h.hvLinks == nil {
		return store.ReportedInterfaces{}
	}
	had, err := h.hvLinks.InterfacesBefore(ctx, hostID, reportsInterfaces(payload, sections))
	if err != nil {
		slog.Warn("hypervisor: could not read the interfaces of a host", "host_id", hostID, "error", err)
	}
	return had
}

func (h *InstallHandler) matchHypervisorGuest(ctx context.Context, before *models.Host, had store.ReportedInterfaces, payload *store.ReportPayload, sections store.ReportSections, interfaces []models.NetworkInterface) {
	if h.hvLinks == nil {
		return
	}
	var macs []string
	if reportsInterfaces(payload, sections) {
		macs = make([]string, 0, len(interfaces))
		for i := range interfaces {
			if mac := interfaces[i].MACAddress; mac != "" {
				macs = append(macs, strings.ToLower(mac))
			}
		}
	}
	match, err := h.hvLinks.ReportNeedsMatch(ctx, before, had, payload.MachineID, macs)
	if err != nil {
		slog.Warn("hypervisor: could not check a report for guests", "host_id", before.ID, "error", err)
		return
	}
	if match {
		h.hvMatcher.Request(ctx)
	}
}

// dropNodePermissions removes the permissions only a hypervisor node can give from any other host's report.
func (h *InstallHandler) dropNodePermissions(ctx context.Context, hostID string, p *models.HostPermissions) {
	if p == nil || h.hvLinks == nil || (p.AllowGuestInventory == nil && p.AllowGuestSnapshots == nil && p.GuestSnapshotMaxUsedPercent == nil) {
		return
	}
	if node, err := h.hvLinks.IsNode(ctx, hostID); err != nil || !node {
		p.AllowGuestInventory, p.AllowGuestSnapshots, p.GuestSnapshotMaxUsedPercent = nil, nil, nil
	}
}

// HypervisorMatcher asks for links to be matched again. Any number of requests in a context become one run.
type HypervisorMatcher struct {
	links *store.HypervisorsStore
	queue *asynq.Client
	redis *hostctx.RedisResolver
	now   func() time.Time
}

// NewHypervisorMatcher creates the matcher. Without a queue it matches at once.
func NewHypervisorMatcher(links *store.HypervisorsStore, q *asynq.Client, r *hostctx.RedisResolver) *HypervisorMatcher {
	return &HypervisorMatcher{links: links, queue: q, redis: r, now: time.Now}
}

// Request marks the context as needing a match. What changed is stored already, so a request that fails here is made
// good by the hourly run.
func (m *HypervisorMatcher) Request(ctx context.Context) {
	if m == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if m.queue != nil {
		if err := queue.RequestHypervisorMatch(ctx, m.redis.RDB(ctx), m.queue, hostctx.TenantHostKey(ctx)); err != nil {
			slog.Warn("hypervisor: could not queue matching; the hourly run will do it", "error", err)
		}
		return
	}
	if err := m.links.Match(ctx, m.now().UTC(), nil); err != nil {
		slog.Warn("hypervisor: matching failed", "error", err)
	}
}

// WithMatcher makes guest lists ask m for a match.
func (h *HypervisorsHandler) WithMatcher(m *HypervisorMatcher) *HypervisorsHandler {
	h.matcher = m
	return h
}
