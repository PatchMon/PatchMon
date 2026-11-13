package handler

import (
	"context"
	"encoding/json"
	"errors"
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
	before, _ := h.store.PolicyRings(r.Context(), p.ID)
	if err := h.store.ReplacePolicyRings(r.Context(), p.ID, b.Rings, h.checkPolicy(r, p)); err != nil {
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

func rolloutJSON(ro *db.Rollout) map[string]any {
	m := map[string]any{"id": ro.ID, "policy_id": ro.PolicyID, "policy_name": ro.PolicyName, "trigger": ro.Trigger, "trigger_ref": ro.TriggerRef,
		"status": ro.Status, "current_ring": ro.CurrentRing, "halted_reason": ro.HaltedReason,
		"created_at": tsPtr(ro.CreatedAt.Time, ro.CreatedAt.Valid), "completed_at": tsPtr(ro.CompletedAt.Time, ro.CompletedAt.Valid),
		"ring_started_at": tsPtr(ro.RingStartedAt.Time, ro.RingStartedAt.Valid), "soak_until": tsPtr(ro.SoakUntil.Time, ro.SoakUntil.Valid)}
	if len(ro.PackageSet) > 0 {
		m["package_set"] = json.RawMessage(ro.PackageSet)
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
		out = append(out, rolloutJSON(&rows[i]))
	}
	JSON(w, http.StatusOK, map[string]any{"rollouts": out})
}

// GetRollout handles GET /rollouts/{rolloutId}: the rollout, its hosts by ring and its events.
func (h *PoliciesHandler) GetRollout(w http.ResponseWriter, r *http.Request) {
	ro, hosts, events, err := h.store.Rollout(r.Context(), chi.URLParam(r, "rolloutId"))
	if err != nil {
		h.writeRolloutError(w, err)
		return
	}
	hostOut := make([]map[string]any, 0, len(hosts))
	for _, hr := range hosts {
		m := map[string]any{"host_id": hr.HostID, "ring": hr.RingOrdinal, "status": hr.Status, "patch_run_id": hr.PatchRunID, "detail": hr.Detail,
			"run_status": hr.RunStatus}
		if len(hr.Planned) > 0 {
			m["planned"] = json.RawMessage(hr.Planned)
		}
		hostOut = append(hostOut, m)
	}
	eventOut := make([]map[string]any, 0, len(events))
	for _, e := range events {
		m := map[string]any{"id": e.ID, "event": e.Event, "host_id": e.HostID, "user_id": e.UserID, "created_at": tsPtr(e.CreatedAt.Time, e.CreatedAt.Valid)}
		if len(e.Detail) > 0 {
			m["detail"] = json.RawMessage(e.Detail)
		}
		eventOut = append(eventOut, m)
	}
	out := rolloutJSON(ro)
	out["hosts"], out["events"] = hostOut, eventOut
	JSON(w, http.StatusOK, out)
}

func (h *PoliciesHandler) writeRolloutError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrRolloutNotFound):
		Error(w, http.StatusNotFound, "Rollout not found")
	case errors.Is(err, store.ErrRolloutState):
		Error(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrRolloutHost):
		Error(w, http.StatusNotFound, err.Error())
	default:
		h.writeStoreError(w, err)
	}
}

func actorID(r *http.Request) *string {
	if id, _ := r.Context().Value(middleware.UserIDKey).(string); id != "" {
		return &id
	}
	return nil
}

// ResumeRollout handles POST /rollouts/{rolloutId}/resume.
func (h *PoliciesHandler) ResumeRollout(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "rolloutId")
	if err := h.store.ResumeRollout(r.Context(), id, actorID(r)); err != nil {
		h.writeRolloutError(w, err)
		return
	}
	h.record(r, auditEventRolloutResumed, map[string]any{"rollout_id": id})
	h.GetRollout(w, r)
}

// SkipRolloutHost handles POST /rollouts/{rolloutId}/skip-host with {"host_id": "..."}.
func (h *PoliciesHandler) SkipRolloutHost(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "rolloutId")
	var b struct {
		HostID string `json:"host_id"`
	}
	if !decodeLimited(w, r, &b) {
		return
	}
	if strings.TrimSpace(b.HostID) == "" {
		writeValidation(w, []policy.FieldError{{Field: "host_id", Message: "is required"}})
		return
	}
	if err := h.store.SkipRolloutHost(r.Context(), id, b.HostID, actorID(r)); err != nil {
		h.writeRolloutError(w, err)
		return
	}
	h.record(r, auditEventRolloutHostSkipped, map[string]any{"rollout_id": id, "host_id": b.HostID})
	h.GetRollout(w, r)
}

// OverrideRollout handles POST /rollouts/{rolloutId}/override: the next ring starts now. It needs can_manage_patching too.
func (h *PoliciesHandler) OverrideRollout(w http.ResponseWriter, r *http.Request) {
	if !h.hasPermission(r, "can_manage_patching") {
		writePolicyPermissionError(w, errAutoPatchPermission)
		return
	}
	id := chi.URLParam(r, "rolloutId")
	setFor := func(ctx context.Context, q *db.Queries, rows []db.ListRolloutRingHostsRow) ([]byte, error) {
		set, err := policysched.BuildPackageSet(ctx, q, rows, nil, id)
		if err != nil {
			return nil, err
		}
		return json.Marshal(set)
	}
	if err := h.store.OverrideRollout(r.Context(), id, actorID(r), setFor); err != nil {
		h.writeRolloutError(w, err)
		return
	}
	h.record(r, auditEventRolloutOverridden, map[string]any{"rollout_id": id, "at": time.Now().UTC().Format(time.RFC3339)})
	h.GetRollout(w, r)
}
