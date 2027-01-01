package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
)

type nextActivity struct {
	// Kind is approval, validation, run, reboot, window, available, halted, none, or unknown for a client user who is not told about the policy.
	Kind          string  `json:"kind"`
	RunID         string  `json:"run_id,omitempty"`
	StartsAt      *string `json:"starts_at"`
	EndsAt        *string `json:"ends_at"`
	Timezone      string  `json:"timezone,omitempty"`
	PolicyName    string  `json:"policy_name,omitempty"`
	NotBefore     bool    `json:"not_before"`
	NeedsApproval bool    `json:"needs_approval,omitempty"`
	SecurityOnly  bool    `json:"security_only,omitempty"`
}

// NextActivityHandler says what happens next to a host: its patching, or a reboot that comes first.
type NextActivityHandler struct {
	db       database.DBProvider
	patching *PatchingHandler
}

// NewNextActivityHandler creates a NextActivityHandler.
func NewNextActivityHandler(d database.DBProvider, p *PatchingHandler) *NextActivityHandler {
	return &NextActivityHandler{db: d, patching: p}
}

func isoTime(t time.Time) *string {
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// Get handles GET /hosts/{hostId}/next-activity.
func (h *NextActivityHandler) Get(w http.ResponseWriter, r *http.Request) {
	next, err := h.next(r.Context(), chi.URLParam(r, "hostId"), time.Now().UTC())
	switch {
	case errors.Is(err, policy.ErrHostNotFound):
		JSON(w, http.StatusNotFound, map[string]string{"error": "Host not found"})
	case err != nil:
		h.patching.log.Error("patching: failed to work out the next activity of a host", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to work out what happens next"})
	default:
		JSON(w, http.StatusOK, next)
	}
}

func (h *NextActivityHandler) next(ctx context.Context, hostID string, now time.Time) (*nextActivity, error) {
	if !utf8.ValidString(hostID) || strings.ContainsRune(hostID, 0) {
		return nil, policy.ErrHostNotFound
	}
	d := h.db.DB(ctx)
	if ok, err := d.Queries.HostExists(ctx, hostID); err != nil {
		return nil, err
	} else if !ok {
		return nil, policy.ErrHostNotFound
	}
	runs, err := d.Queries.ListUpcomingRunsForHost(ctx, hostID)
	if err != nil {
		return nil, err
	}
	client := clientscope.IsClient(ctx)
	if client {
		// A policy run's deadline is the end of its window, which not every client user is told.
		for i := range runs {
			runs[i].DispatchDeadline.Valid = false
		}
	}
	var reboot *nextActivity
	if !client {
		if reboot, err = nextReboot(ctx, d, hostID, now); err != nil {
			return nil, err
		}
	}
	open, preview := nextRun(runs, now)
	if open != nil {
		if reboot.before(open, now) {
			return reboot, nil
		}
		if open.StartsAt != nil {
			open.NotBefore = client
			if !client {
				open.NotBefore, err = policysched.HeldByRules(ctx, d.Queries, hostID, false)
			}
		}
		return open, err
	}
	var planned *nextActivity
	if client {
		planned = h.clientNextWindow(ctx, hostID)
	} else if planned, err = h.policyNext(ctx, d, hostID, now); err != nil {
		return nil, err
	}
	if reboot.before(planned, now) {
		return reboot, nil
	}
	if preview != nil && (planned.Kind == policysched.NextNothing || planned.Kind == "unknown") {
		return preview, nil
	}
	return planned, nil
}

// nextReboot returns the reboot that is queued for the host, without a time once it is due, or nil.
func nextReboot(ctx context.Context, d *database.DB, hostID string, now time.Time) (*nextActivity, error) {
	at, err := d.Queries.GetQueuedRebootTime(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a := &nextActivity{Kind: "reboot"}
	if at.Valid && at.Time.After(now) {
		a.StartsAt = isoTime(at.Time)
		a.NotBefore, err = policysched.HeldByRules(ctx, d.Queries, hostID, true)
	}
	return a, err
}

// before reports whether the reboot a comes before next. Patching without a known time does not hide a planned reboot.
func (a *nextActivity) before(next *nextActivity, now time.Time) bool {
	if a == nil {
		return false
	}
	switch next.Kind {
	case policysched.NextNothing, policysched.NextAvailable, policysched.NextHalted:
		return true
	}
	at := a.StartsAt
	if at == nil {
		at = isoTime(now)
	}
	return next.StartsAt != nil && *at < *next.StartsAt
}

// nextRun returns the run that keeps the scheduler from starting another one on the host, an approval before the rest,
// and a preview that waits for approval. The scheduler takes no notice of a preview.
func nextRun(runs []db.ListUpcomingRunsForHostRow, now time.Time) (open, preview *nextActivity) {
	for _, r := range runs {
		switch r.Status {
		case "pending_approval":
			if r.DispatchDeadline.Valid && !r.DispatchDeadline.Time.After(now) {
				continue
			}
			a := &nextActivity{Kind: "approval", RunID: r.ID}
			if r.DispatchDeadline.Valid {
				a.EndsAt = isoTime(r.DispatchDeadline.Time)
			}
			return a, nil
		case "validated":
			if preview == nil {
				preview = &nextActivity{Kind: "approval", RunID: r.ID}
			}
		default:
			if open != nil {
				continue
			}
			open = &nextActivity{Kind: "run", RunID: r.ID}
			switch {
			case r.Status == "pending_validation":
				open.Kind = "validation"
			case r.Status == "scheduled" && r.ScheduledAt.Valid && r.ScheduledAt.Time.After(now):
				open.StartsAt = isoTime(r.ScheduledAt.Time)
			}
		}
	}
	return open, preview
}

func (h *NextActivityHandler) clientNextWindow(ctx context.Context, hostID string) *nextActivity {
	w, err := h.patching.clientWindow(ctx, hostID)
	if err != nil {
		h.patching.log.Warn("patching: could not show a client user the host's next window", "error", err)
	}
	if err != nil || w == nil || !w.known {
		return &nextActivity{Kind: "unknown"}
	}
	return &nextActivity{Kind: policysched.NextWindow, StartsAt: isoTime(w.start), EndsAt: isoTime(w.end), NotBefore: !w.open}
}

func (h *NextActivityHandler) policyNext(ctx context.Context, d *database.DB, hostID string, now time.Time) (*nextActivity, error) {
	n, err := policysched.NextFor(ctx, d, hostID, h.patching.resolveOrgTimezone(ctx), now)
	if err != nil {
		return nil, err
	}
	out := &nextActivity{Kind: n.Kind, PolicyName: n.PolicyName, NotBefore: n.NotBefore, NeedsApproval: n.NeedsApproval, SecurityOnly: n.SecurityOnly}
	if n.Kind == policysched.NextWindow {
		out.StartsAt, out.EndsAt, out.Timezone = isoTime(n.Start), isoTime(n.End), n.Location.String()
	}
	return out, nil
}
