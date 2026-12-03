package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/puddle/v2"
)

const attentionFailureWindow = 24 * time.Hour

// AttentionHandler serves the dashboard's Needs attention list.
type AttentionHandler struct {
	attention   *store.AttentionStore
	permissions *store.PermissionsStore
	settings    *store.SettingsStore
	agents      connectedAgents
	policies    effectivePolicies
	now         func() time.Time
	log         *slog.Logger
}

// NewAttentionHandler creates an attention handler.
func NewAttentionHandler(attention *store.AttentionStore, permissions *store.PermissionsStore, settings *store.SettingsStore, log *slog.Logger) *AttentionHandler {
	if log == nil {
		log = slog.Default()
	}
	return &AttentionHandler{attention: attention, permissions: permissions, settings: settings, now: time.Now, log: log}
}

// WithConnectedAgents sets the source of live agent connections.
func (h *AttentionHandler) WithConnectedAgents(a connectedAgents) *AttentionHandler {
	h.agents = a
	return h
}

// WithPolicies lets the list tell whether the caller's own requests need a second approver.
func (h *AttentionHandler) WithPolicies(p effectivePolicies) *AttentionHandler {
	h.policies = p
	return h
}

// Get handles GET /dashboard/attention.
func (h *AttentionHandler) Get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	role, _ := ctx.Value(middleware.UserRoleKey).(string)
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	perms, err := h.permissions.GetByRole(ctx, role)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "dashboard attention: role permissions", err, "role", role)
		return
	}
	if err != nil || perms == nil {
		Error(w, http.StatusForbidden, "Access denied")
		return
	}

	now := h.now()
	interval := 60
	alertsEnabled := false
	s, err := h.settings.GetFirst(ctx)
	if err == nil && s != nil {
		if s.UpdateInterval > 0 {
			interval = s.UpdateInterval
		}
		alertsEnabled = s.AlertsEnabled
	} else {
		h.log.Warn("dashboard attention: settings unavailable, leaving alerts out", "error", err)
	}

	p := store.AttentionParams{
		Now:           now,
		StaleBefore:   now.Add(-time.Duration(interval*2) * time.Minute),
		FailedSince:   now.Add(-attentionFailureWindow),
		ViewerID:      userID,
		IncludeHosts:  perms.CanViewHosts,
		IncludeAlerts: perms.CanViewReports && alertsEnabled,
		CanApprove:    perms.CanViewHosts && perms.CanManagePatching,
	}
	if p.IncludeHosts {
		p.ConnectedAPIIDs = []string{}
		if h.agents != nil {
			p.ConnectedAPIIDs = h.agents.GetConnectedApiIDs(hostctx.TenantHostKey(ctx))
		}
	}
	if h.policies != nil {
		p.MustDiffer = func(ctx context.Context, hostID string) bool {
			eff, err := h.policies.ForHost(ctx, hostID)
			if errors.Is(err, policy.ErrHostNotFound) {
				return false
			}
			if err != nil || eff == nil {
				h.log.Warn("dashboard attention: host policy unavailable, treating approval as needing a second person", "host_id", hostID, "error", err)
				return true
			}
			return eff.Approval.ApproverMustDiffer
		}
	}

	out, err := h.attention.Get(ctx, p)
	if attentionUnavailable(err) {
		authfail.WriteUnavailable(w, "dashboard attention", err)
		return
	}
	if err != nil {
		h.log.Error("dashboard attention: query failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load what needs attention")
		return
	}
	JSON(w, http.StatusOK, out)
}

func attentionUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, puddle.ErrClosedPool) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || pgconn.Timeout(err) || pgconn.SafeToRetry(err) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		c := pgErr.Code
		return strings.HasPrefix(c, "08") || strings.HasPrefix(c, "57P0") || c == "57014"
	}
	var netErr net.Error
	var connErr *pgconn.ConnectError
	return errors.As(err, &netErr) || errors.As(err, &connErr)
}
