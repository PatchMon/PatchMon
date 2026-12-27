package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

// Limits on a policy's rings.
const (
	maxRings           = 20
	maxRingTargets     = 200
	maxRingSoakMinutes = 43200
	maxRingWaitMinutes = 10080
)

const (
	auditEventPolicyRingsReplaced = "policy_rings_replaced"
	auditEventRolloutResumed      = "rollout_resumed"
	auditEventRolloutHostSkipped  = "rollout_host_skipped"
	auditEventRolloutOverridden   = "rollout_overridden"
	auditEventRolloutCancelled    = "rollout_cancelled"
)

func ringsJSON(rows []db.ListPolicyRingsRow) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{"id": r.ID, "ordinal": r.Ordinal, "soak_minutes": r.SoakMinutes, "wait_minutes": r.WaitMinutes,
			"targets": json.RawMessage(r.Targets)})
	}
	return out
}

// ListRings handles GET /policies/{policyId}/rings.
func (h *PoliciesHandler) ListRings(w http.ResponseWriter, r *http.Request) {
	p, err := h.store.GetPolicy(r.Context(), chi.URLParam(r, "policyId"))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if p == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	rows, err := h.store.PolicyRings(r.Context(), p.ID)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"rings": ringsJSON(rows)})
}

func validateRings(rings []store.RingInput) []policy.FieldError {
	var errs []policy.FieldError
	if len(rings) > maxRings {
		errs = append(errs, policy.FieldError{Field: "rings", Message: "at most 20 rings"})
	}
	for i, rg := range rings {
		f := func(name string) string { return "rings[" + strconv.Itoa(i) + "]." + name }
		if len(rg.Targets) == 0 || len(rg.Targets) > maxRingTargets {
			errs = append(errs, policy.FieldError{Field: f("targets"), Message: "must list 1 to 200 groups or hosts"})
		}
		for _, t := range rg.Targets {
			if (t.Type != "group" && t.Type != "host") || strings.TrimSpace(t.ID) == "" {
				errs = append(errs, policy.FieldError{Field: f("targets"), Message: "each target needs type group or host and an id"})
				break
			}
		}
		if rg.SoakMinutes < 0 || rg.SoakMinutes > maxRingSoakMinutes {
			errs = append(errs, policy.FieldError{Field: f("soak_minutes"), Message: "must be between 0 and 43200"})
		}
		if rg.WaitMinutes != nil && (*rg.WaitMinutes < 1 || *rg.WaitMinutes > maxRingWaitMinutes) {
			errs = append(errs, policy.FieldError{Field: f("wait_minutes"), Message: "must be between 1 and 10080"})
		}
	}
	return errs
}

// PutRings handles PUT /policies/{policyId}/rings with {"rings": [...]}: the list replaces the policy's rings, first ring first.
func (h *PoliciesHandler) PutRings(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Rings []store.RingInput `json:"rings"`
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	if errs := validateRings(b.Rings); len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	p, err := h.store.GetPolicy(r.Context(), chi.URLParam(r, "policyId"))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	if p == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	before, err := h.store.ReplacePolicyRings(r.Context(), p.ID, b.Rings, h.checkPolicy(r, p))
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	rows, err := h.store.PolicyRings(r.Context(), p.ID)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	h.record(r, auditEventPolicyRingsReplaced, map[string]any{"policy_id": p.ID, "rings_before": ringsJSON(before), "rings_after": ringsJSON(rows)})
	JSON(w, http.StatusOK, map[string]any{"rings": ringsJSON(rows)})
}

func rolloutJSON(ro *db.Rollout, withSet bool) map[string]any {
	m := map[string]any{"id": ro.ID, "policy_id": ro.PolicyID, "policy_name": ro.PolicyName, "trigger": ro.Trigger, "trigger_ref": ro.TriggerRef,
		"status": ro.Status, "current_ring": ro.CurrentRing, "halted_reason": ro.HaltedReason,
		"created_at": tsPtr(ro.CreatedAt.Time, ro.CreatedAt.Valid), "completed_at": tsPtr(ro.CompletedAt.Time, ro.CompletedAt.Valid),
		"ring_started_at": tsPtr(ro.RingStartedAt.Time, ro.RingStartedAt.Valid), "soak_until": tsPtr(ro.SoakUntil.Time, ro.SoakUntil.Valid),
		"ring_window_at": tsPtr(ro.RingWindowAt.Time, ro.RingWindowAt.Valid)}
	if len(ro.PackageSet) > 0 {
		var set map[string]map[string]string
		if json.Unmarshal(ro.PackageSet, &set) == nil {
			counts := make(map[string]int, len(set))
			for platform, pkgs := range set {
				counts[platform] = len(pkgs)
			}
			m["package_set_counts"] = counts
		}
		if withSet {
			m["package_set"] = json.RawMessage(ro.PackageSet)
		}
	}
	if len(ro.Rings) > 0 {
		m["rings"] = json.RawMessage(ro.Rings)
	}
	return m
}

// ListRollouts handles GET /policies/{policyId}/rollouts.
func (h *PoliciesHandler) ListRollouts(w http.ResponseWriter, r *http.Request) {
	rows, err := h.store.RolloutsForPolicy(r.Context(), chi.URLParam(r, "policyId"), 50)
	if err != nil {
		h.writeStoreError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for i := range rows {
		out = append(out, rolloutJSON(&rows[i], false))
	}
	JSON(w, http.StatusOK, map[string]any{"rollouts": out})
}

const (
	defaultRolloutEvents = 100
	maxRolloutEvents     = 500
)

func queryInt(r *http.Request, name string, def, lo, hi int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}

// GetRollout handles GET /rollouts/{rolloutId}?limit=&offset=&include=package_set: the rollout, its hosts by
// ring, a page of its events, oldest first (100 by default, at most 500), and package counts per platform
// (the versions themselves only with include=package_set).
func (h *PoliciesHandler) GetRollout(w http.ResponseWriter, r *http.Request) {
	limit, ok := queryInt(r, "limit", defaultRolloutEvents, 1, maxRolloutEvents)
	offset, ok2 := queryInt(r, "offset", 0, 0, math.MaxInt32)
	if !ok || !ok2 {
		writeValidation(w, []policy.FieldError{{Field: "limit", Message: "limit must be 1 to 500 and offset 0 or more"}})
		return
	}
	h.writeRollout(w, r, chi.URLParam(r, "rolloutId"), int32(limit), int32(offset), r.URL.Query().Get("include") == "package_set")
}

// rolloutTexts selects what a rollout reads: itself, its hosts with their runs, and a page of its events.
const rolloutTexts = `SELECT r::text FROM rollouts r WHERE id = $1
	UNION ALL SELECT concat(CASE WHEN $4::boolean OR octet_length(planned::text) <= 8000 THEN planned END, detail) FROM rollout_ring_hosts WHERE rollout_id = $1
	UNION ALL (SELECT detail::text FROM rollout_events WHERE rollout_id = $1 ORDER BY created_at, id LIMIT $2 OFFSET $3)`

func (h *PoliciesHandler) writeRollout(w http.ResponseWriter, r *http.Request, id string, limit, offset int32, withSet bool) {
	place := placeForRows(w, r, h.store, rolloutTexts, id, limit, offset, withSet)
	if place == nil {
		return
	}
	defer place.done()
	d, err := h.store.Rollout(r.Context(), id, limit, offset, withSet)
	if err != nil {
		h.writeRolloutError(w, r, "", id, err)
		return
	}
	hostOut := make([]map[string]any, 0, len(d.Hosts))
	for _, hr := range d.Hosts {
		m := map[string]any{"host_id": hr.HostID, "ring": hr.RingOrdinal, "status": hr.Status, "patch_run_id": hr.PatchRunID, "detail": hr.Detail,
			"run_status": hr.RunStatus, "platform": hr.Platform}
		if len(hr.Planned) > 0 {
			m["planned"] = json.RawMessage(hr.Planned)
		}
		if hr.PlannedLeftOut {
			m["planned_left_out"] = true
		}
		if hr.WaitingReason != nil && d.Rollout.Status == policysched.RolloutRunning && hr.RingOrdinal == d.Rollout.CurrentRing {
			m["waiting_reason"] = *hr.WaitingReason
		}
		hostOut = append(hostOut, m)
	}
	eventOut := make([]map[string]any, 0, len(d.Events))
	for _, e := range d.Events {
		m := map[string]any{"id": e.ID, "event": e.Event, "host_id": e.HostID, "user_id": e.UserID, "created_at": tsPtr(e.CreatedAt.Time, e.CreatedAt.Valid)}
		if len(e.Detail) > 0 {
			m["detail"] = json.RawMessage(e.Detail)
		}
		eventOut = append(eventOut, m)
	}
	out := rolloutJSON(&d.Rollout, withSet)
	out["hosts"], out["events"] = hostOut, eventOut
	out["events_total"], out["events_limit"], out["events_offset"] = d.EventsTotal, limit, offset
	place.json(out)
}

// writeRolloutError writes the error of a rollout read or action; a refused action (event set) is audited.
func (h *PoliciesHandler) writeRolloutError(w http.ResponseWriter, r *http.Request, event, id string, err error) {
	status := 0
	switch {
	case errors.Is(err, store.ErrRolloutNotFound):
		Error(w, http.StatusNotFound, "Rollout not found")
	case errors.Is(err, store.ErrRolloutState), errors.Is(err, store.ErrRolloutRingMoved):
		status = http.StatusConflict
		Error(w, status, err.Error())
	case errors.Is(err, store.ErrRolloutHost):
		Error(w, http.StatusNotFound, err.Error())
	case writePolicyPermissionError(w, err):
		status = http.StatusForbidden
	default:
		h.writeStoreError(w, err)
	}
	if event != "" && status != 0 {
		h.recordRefused(r, event, map[string]any{"rollout_id": id, "status": status, "reason": err.Error()})
	}
}

func (h *PoliciesHandler) recordRefused(r *http.Request, event string, meta map[string]any) {
	if h.audit == nil {
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	if err := h.audit.Record(r.Context(), newAuditEntry(r, event, actor, "", false, meta)); err != nil {
		slog.Warn("policies: audit write failed", "event", event, "error", err)
	}
}

func actorID(r *http.Request) *string {
	if id, _ := r.Context().Value(middleware.UserIDKey).(string); id != "" {
		return &id
	}
	return nil
}

// rolloutCheck is what every rollout action needs, read against the rollout's hosts: can_manage_patching,
// and can_reboot_hosts when a host's runs under its policy may reboot it.
func (h *PoliciesHandler) rolloutCheck(r *http.Request) store.RolloutCheck {
	canPatch, canReboot := h.hasPermission(r, "can_manage_patching"), h.hasPermission(r, "can_reboot_hosts")
	return func(ctx context.Context, q *db.Queries, ro *db.Rollout) error {
		if !canPatch {
			return errAutoPatchPermission
		}
		if canReboot {
			return nil
		}
		ids, err := q.ListRolloutHostIDs(ctx, ro.ID)
		if err != nil || len(ids) == 0 {
			return err
		}
		autos, err := policy.AutomationFor(ctx, q, ids)
		if err != nil {
			return err
		}
		for _, a := range autos {
			if a.Reboots() {
				return errAutoRebootPermission
			}
		}
		return nil
	}
}

type rolloutActionBody struct {
	FromRing *int32 `json:"from_ring"`
	HostID   string `json:"host_id"`
}

// rolloutAction decodes {"from_ring": N, ...}, runs act and writes the rollout. from_ring must be the
// rollout's current ring, so an action meant for one ring never lands on the next.
func (h *PoliciesHandler) rolloutAction(w http.ResponseWriter, r *http.Request, event string, needHost bool,
	act func(ctx context.Context, id string, b rolloutActionBody, check store.RolloutCheck) error) {
	id := chi.URLParam(r, "rolloutId")
	if !h.hasPermission(r, "can_manage_patching") {
		h.writeRolloutError(w, r, event, id, errAutoPatchPermission)
		return
	}
	var b rolloutActionBody
	if !decodeLimited(w, r, &b) {
		return
	}
	var errs []policy.FieldError
	if b.FromRing == nil || *b.FromRing < 1 {
		errs = append(errs, policy.FieldError{Field: "from_ring", Message: "is required: the ring the action is for"})
	}
	if needHost && strings.TrimSpace(b.HostID) == "" {
		errs = append(errs, policy.FieldError{Field: "host_id", Message: "is required"})
	}
	if len(errs) > 0 {
		writeValidation(w, errs)
		return
	}
	if err := act(r.Context(), id, b, h.rolloutCheck(r)); err != nil {
		h.writeRolloutError(w, r, event, id, err)
		return
	}
	meta := map[string]any{"rollout_id": id, "from_ring": *b.FromRing, "at": time.Now().UTC().Format(time.RFC3339)}
	if needHost {
		meta["host_id"] = b.HostID
	}
	h.record(r, event, meta)
	h.writeRollout(w, r, id, defaultRolloutEvents, 0, false)
}

// ResumeRollout handles POST /rollouts/{rolloutId}/resume with {"from_ring": N}.
func (h *PoliciesHandler) ResumeRollout(w http.ResponseWriter, r *http.Request) {
	h.rolloutAction(w, r, auditEventRolloutResumed, false, func(ctx context.Context, id string, b rolloutActionBody, check store.RolloutCheck) error {
		return h.store.ResumeRollout(ctx, id, *b.FromRing, actorID(r), check)
	})
}

// SkipRolloutHost handles POST /rollouts/{rolloutId}/skip-host with {"from_ring": N, "host_id": "..."}.
func (h *PoliciesHandler) SkipRolloutHost(w http.ResponseWriter, r *http.Request) {
	h.rolloutAction(w, r, auditEventRolloutHostSkipped, true, func(ctx context.Context, id string, b rolloutActionBody, check store.RolloutCheck) error {
		return h.store.SkipRolloutHost(ctx, id, b.HostID, *b.FromRing, actorID(r), check)
	})
}

// OverrideRollout handles POST /rollouts/{rolloutId}/override with {"from_ring": N}: the next ring starts now.
func (h *PoliciesHandler) OverrideRollout(w http.ResponseWriter, r *http.Request) {
	setFor := func(ctx context.Context, q *db.Queries, rows []db.ListRolloutRingHostsRow) ([]byte, error) {
		set, _, err := policysched.BuildPackageSet(ctx, q, rows)
		if err != nil {
			return nil, err
		}
		return json.Marshal(set)
	}
	h.rolloutAction(w, r, auditEventRolloutOverridden, false, func(ctx context.Context, id string, b rolloutActionBody, check store.RolloutCheck) error {
		return h.store.OverrideRollout(ctx, id, *b.FromRing, actorID(r), check, setFor)
	})
}

// CancelRollout handles POST /rollouts/{rolloutId}/cancel with {"from_ring": N}: the rollout is abandoned.
// Stopping is always safe, so it needs can_manage_patching only.
func (h *PoliciesHandler) CancelRollout(w http.ResponseWriter, r *http.Request) {
	h.rolloutAction(w, r, auditEventRolloutCancelled, false, func(ctx context.Context, id string, b rolloutActionBody, _ store.RolloutCheck) error {
		return h.store.CancelRollout(ctx, id, *b.FromRing, actorID(r), nil)
	})
}
