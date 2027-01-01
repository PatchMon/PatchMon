package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	updatesAll      = "all"
	updatesSecurity = "security"
	updatesPackages = "packages"

	startPolicy = "policy"
	startNow    = "now"
)

// jobWarning is something about a run that was created and that its requester should know.
type jobWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// jobTargets is what a run or a dry run is about.
type jobTargets struct {
	Updates      string   `json:"updates"`
	PackageNames []string `json:"package_names"`
}

// jobRun is what can be asked for with a run.
type jobRun struct {
	jobTargets
	RebootPolicy    string `json:"reboot_policy"`
	Start           string `json:"start"`
	WaitForApproval bool   `json:"wait_for_approval"`
}

func (t jobTargets) refusal() *runRequestError {
	switch t.Updates {
	case updatesPackages:
		if len(t.PackageNames) == 0 {
			return badRunRequest("updates is packages, so package_names must name at least one package")
		}
	case updatesAll, updatesSecurity:
		if len(t.PackageNames) > 0 {
			return badRunRequest("Send package_names only when updates is packages")
		}
	default:
		return badRunRequest("updates must be all, security or packages")
	}
	return nil
}

// scheduleOverride is the web page's name for start.
func scheduleOverride(start string) (string, *runRequestError) {
	switch start {
	case "", startPolicy:
		return "", nil
	case startNow:
		return "immediate", nil
	}
	return "", badRunRequest("start must be policy or now")
}

// decodeJob reads the body of a request that starts work. It refuses a field it does not know, so that no wish is left out silently.
func decodeJob(w http.ResponseWriter, r *http.Request, v any, needed bool) bool {
	dec := jsonlimit.NewDecoder(r)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if errors.Is(err, io.EOF) && !needed {
		return true
	}
	message := "Invalid request body"
	if err == nil {
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			return true
		}
	} else if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		message = "Unknown field " + name
	}
	Error(w, http.StatusBadRequest, message)
	return false
}

// shownRefusal leaves out of a refusal what a scope that only writes must not read.
func shownRefusal(body map[string]any) map[string]any {
	out := map[string]any{}
	for from, to := range map[string]string{"error": "error", "code": "code", "message": "message", "rejected": "rejected", "patch_run_id": "run_id"} {
		if v, ok := body[from]; ok {
			out[to] = v
		}
	}
	return out
}

func refuseJob(w http.ResponseWriter, e *runRequestError) { JSON(w, e.Status, shownRefusal(e.Body)) }

// pass answers with the refusal that a handler of the web page gave.
func (a *webAnswer) pass(w http.ResponseWriter) {
	var body map[string]any
	_ = json.Unmarshal(a.body.Bytes(), &body)
	JSON(w, a.status, shownRefusal(body))
}

// mayReboot refuses a run that can reboot its host unless the credential and its owner may reboot hosts.
func (h *APIWritesHandler) mayReboot(w http.ResponseWriter, r *http.Request, policy string) bool {
	if policy == "" || policy == store.RebootPolicyNever || h.may(r, "reboot", "run") {
		return true
	}
	JSON(w, http.StatusForbidden, map[string]string{"error": "Access denied", "code": "reboot_permission_required",
		"message": "A run that can reboot its host needs an API key with the permission to run reboot, and an owner with the permission " + apiscope.PermissionNames("can_reboot_hosts")})
	return false
}

// body makes the run that the web page would ask for on host.
func (t jobTargets) body(h *PatchingHandler, r *http.Request, host *models.Host) (*triggerBody, []jobWarning, *runRequestError) {
	body := &triggerBody{HostID: host.ID, PatchType: "patch_package", PackageNames: t.PackageNames, RebootPolicy: store.RebootPolicyNever}
	switch t.Updates {
	case updatesAll:
		body.PatchType = "patch_all"
	case updatesSecurity:
		names, more, err := h.securityTargets(r.Context(), host)
		var refused *policysched.RefusedError
		switch {
		case errors.Is(err, policysched.ErrNothingToPatch):
			return nil, nil, &runRequestError{Status: http.StatusConflict, Body: map[string]any{"error": "No security updates are pending on this host", "code": "nothing_to_install"}}
		case errors.As(err, &refused):
			return nil, nil, &runRequestError{Status: http.StatusConflict, Body: map[string]any{"error": refused.Reason, "code": "security_only_not_possible"}}
		case err != nil:
			h.log.Error("scoped api: could not read the security updates", "host_id", host.ID, "error", err)
			return nil, nil, serverRunError("Failed to read the host's security updates")
		}
		body.PackageNames = names
		if more > 0 {
			return body, []jobWarning{{"more_security_updates", strconv.Itoa(more) + " more security updates are pending. A run installs " + strconv.Itoa(maxPatchTargets) + " at most, so start another one after it"}}, nil
		}
	}
	return body, nil, nil
}

func (j jobRun) body(h *PatchingHandler, r *http.Request, host *models.Host) (*triggerBody, []jobWarning, *runRequestError) {
	body, warnings, e := j.jobTargets.body(h, r, host)
	if e != nil {
		return nil, nil, e
	}
	return j.options(body), warnings, nil
}

func (j jobRun) options(body *triggerBody) *triggerBody {
	body.ScheduleOverride, _ = scheduleOverride(j.Start)
	body.PendingApproval = j.WaitForApproval
	body.RebootPolicy = j.RebootPolicy
	if body.RebootPolicy == "" {
		body.RebootPolicy = store.RebootPolicyNever
	}
	return body
}

// optionsRefusal checks the options of a run.
func (j jobRun) optionsRefusal() *runRequestError {
	if _, e := scheduleOverride(j.Start); e != nil {
		return e
	}
	return j.options(&triggerBody{PatchType: "patch_all"}).validate()
}

// passedDryRun is the run that installs what a passed dry run of the host found, as approving the dry run on the web page does.
func (h *APIWritesHandler) passedDryRun(r *http.Request, host *models.Host, id string) (*triggerBody, *runRequestError) {
	notFound := &runRequestError{Status: http.StatusNotFound, Body: map[string]any{"error": "Dry run not found"}}
	if !isValidPatchUUID(id) {
		return nil, notFound
	}
	run, err := h.patching.patchRuns.GetByID(r.Context(), id)
	if err != nil {
		h.patching.log.Error("scoped api: could not read a dry run", "patch_run_id", id, "error", err)
		return nil, serverRunError("Failed to load the dry run")
	}
	if run == nil || run.HostID != host.ID {
		return nil, notFound
	}
	if _, _, fromPolicy := policyRunTiming(run.PolicySnapshot); fromPolicy || !run.DryRun || run.Status != "validated" {
		return nil, dryRunNotUsable()
	}
	body, e := retryTriggerBody(run)
	if e != nil {
		return nil, e
	}
	if store.IsWindowsOSType(host.OSType) && run.PatchType == "patch_package" {
		items, err := h.patching.patchRuns.ListItems(r.Context(), id)
		if err != nil {
			h.patching.log.Error("scoped api: could not read the items of a dry run", "patch_run_id", id, "error", err)
			return nil, serverRunError("Failed to load the dry run")
		}
		found := itemsForApproval(run.Status, items)
		if len(found) == 0 {
			return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]any{"error": "The dry run found nothing to install", "code": "nothing_to_install"}}
		}
		body.PackageName, body.PackageNames = "", itemTitles(found)
	}
	body.passedDryRun = &run.ID
	return body, nil
}

// jobAnswer describes a run that was created, without anything that only patching:get shows.
func jobAnswer(hostID string, out *triggerOutcome, dryRun bool, warnings []jobWarning) map[string]any {
	all := append([]jobWarning{}, warnings...)
	if out.NotReady != nil {
		all = append(all, jobWarning{hypervisor.SnapshotNotReady, "The host will be patched without the snapshot that its policy asks for. " + out.NotReady.Message(false)})
	}
	answer := map[string]any{"run_id": out.PatchRunID, "host_id": hostID, "status": out.Status, "run_at": nil, "pending_approval": out.PendingApproval,
		"warnings": all, "message": triggerResponse(out, dryRun)["message"]}
	if !out.PendingApproval {
		answer["run_at"] = out.RunAt.UTC().Format(time.RFC3339)
	}
	return answer
}

func (h *APIWritesHandler) start(w http.ResponseWriter, r *http.Request, host *models.Host, body *triggerBody, warnings []jobWarning) {
	out, e := h.patching.createTriggeredRun(r, host, body, nil, 0)
	if e != nil {
		refuseJob(w, e)
		return
	}
	apiscope.Note(r.Context(), "run_ids", []string{out.PatchRunID})
	JSON(w, http.StatusAccepted, jobAnswer(host.ID, out, body.DryRun, warnings))
}

// StartDryRun handles POST /api/v1/api/hosts/{hostId}/patching/dry_run.
func (h *APIWritesHandler) StartDryRun(w http.ResponseWriter, r *http.Request) {
	var req jobTargets
	if !decodeJob(w, r, &req, true) {
		return
	}
	if e := req.refusal(); e != nil {
		refuseJob(w, e)
		return
	}
	host, ok := loadHost(w, r, h.hosts.hosts, chi.URLParam(r, "hostId"))
	if !ok {
		return
	}
	if req.Updates == updatesAll && !patchAllDryRunSupported(host) {
		refuseJob(w, &runRequestError{Status: http.StatusBadRequest, Body: map[string]any{"error": "This host cannot do a dry run of all updates. Use security or packages", "code": "dry_run_not_possible"}})
		return
	}
	body, warnings, e := req.body(h.patching, r, host)
	if e != nil {
		refuseJob(w, e)
		return
	}
	body.DryRun = true
	h.start(w, r, host, body, warnings)
}

// StartPatchRun handles POST /api/v1/api/hosts/{hostId}/patching/run.
func (h *APIWritesHandler) StartPatchRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		jobRun
		DryRunID *string `json:"dry_run_id"`
	}
	if !decodeJob(w, r, &req, true) {
		return
	}
	e := req.optionsRefusal()
	if e == nil && req.DryRunID == nil {
		e = req.refusal()
	} else if e == nil && (req.Updates != "" || len(req.PackageNames) > 0) {
		e = badRunRequest("Send dry_run_id without updates and package_names, which come from the dry run")
	}
	if e != nil {
		refuseJob(w, e)
		return
	}
	if !h.mayReboot(w, r, req.RebootPolicy) {
		return
	}
	host, ok := loadHost(w, r, h.hosts.hosts, chi.URLParam(r, "hostId"))
	if !ok {
		return
	}
	var body *triggerBody
	var warnings []jobWarning
	if req.DryRunID == nil {
		body, warnings, e = req.body(h.patching, r, host)
	} else if body, e = h.passedDryRun(r, host, *req.DryRunID); e == nil {
		apiscope.Note(r.Context(), "dry_run_id", *req.DryRunID)
		body = req.options(body)
	}
	if e != nil {
		refuseJob(w, e)
		return
	}
	h.start(w, r, host, body, warnings)
}

// StartPatchRuns handles POST /api/v1/api/patching/runs.
func (h *APIWritesHandler) StartPatchRuns(w http.ResponseWriter, r *http.Request) {
	var req struct {
		jobRun
		HostIDs        []string `json:"host_ids"`
		MaxConcurrent  *int     `json:"max_concurrent"`
		StaggerSeconds *int     `json:"stagger_seconds"`
	}
	if !decodeJob(w, r, &req, true) {
		return
	}
	ids, e := uniqueHostIDs(req.HostIDs, maxBulkPatchHosts)
	if e == nil {
		e = req.optionsRefusal()
	}
	if e == nil {
		e = req.refusal()
	}
	parallel, stagger := defaultBulkPatchParallel, 0
	if e == nil && req.MaxConcurrent != nil {
		if parallel = *req.MaxConcurrent; parallel < 1 || parallel > maxBulkPatchConcurrency {
			e = badRunRequest("max_concurrent must be between 1 and 50")
		}
	}
	if e == nil {
		stagger, e = parseRebootDelay(req.StaggerSeconds, "stagger_seconds")
	}
	if e != nil {
		refuseJob(w, e)
		return
	}
	if !h.mayReboot(w, r, req.RebootPolicy) {
		return
	}
	hosts, err := h.hosts.hosts.GetByIDs(r.Context(), ids)
	if err != nil {
		h.patching.log.Error("scoped api: bulk host lookup failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	if len(hosts) < len(ids) {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	byID := make(map[string]*models.Host, len(hosts))
	for i := range hosts {
		byID[hosts[i].ID] = &hosts[i]
	}
	batch, offset, e := h.patching.resolveBatch(r, nil, parallel, stagger, len(ids))
	if e != nil {
		refuseJob(w, e)
		return
	}
	warnings := map[string][]jobWarning{}
	runs, skipped, started := []map[string]any{}, []map[string]any{}, []string{}
	for _, run := range h.patching.createBatchRuns(r, ids, byID, batch, offset, func(host *models.Host) (*triggerBody, *runRequestError) {
		body, more, e := req.body(h.patching, r, host)
		warnings[host.ID] = more
		return body, e
	}) {
		if run.refusal != nil {
			skip := shownRefusal(run.refusal.Body)
			skip["host_id"] = run.hostID
			if run.refusal.Status >= http.StatusInternalServerError {
				skip["code"] = "server_error"
			}
			skipped = append(skipped, skip)
			continue
		}
		started = append(started, run.out.PatchRunID)
		runs = append(runs, jobAnswer(run.hostID, run.out, false, warnings[run.hostID]))
	}
	apiscope.Note(r.Context(), "batch_id", batch.ID)
	apiscope.Note(r.Context(), "run_ids", started)
	apiscope.Note(r.Context(), "hosts_skipped", len(skipped))
	JSON(w, http.StatusAccepted, map[string]any{"batch_id": batch.ID, "max_concurrent": batch.MaxConcurrent, "stagger_seconds": batch.StaggerSeconds, "runs": runs, "skipped": skipped})
}

// RetryPatchRun handles POST /api/v1/api/patching/runs/{runId}/retry. The credential's owner is who asks for the new run, whoever
// asked for the old one.
func (h *APIWritesHandler) RetryPatchRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "runId")
	var req struct {
		Start string `json:"start"`
	}
	if !decodeJob(w, r, &req, false) {
		return
	}
	override, e := scheduleOverride(req.Start)
	if e != nil {
		refuseJob(w, e)
		return
	}
	if !isValidPatchUUID(id) {
		Error(w, http.StatusNotFound, "Patch run not found")
		return
	}
	src, err := h.patching.patchRuns.GetByID(r.Context(), id)
	if err != nil {
		h.patching.log.Error("scoped api: could not read the run to retry", "patch_run_id", id, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load patch run")
		return
	}
	if src == nil {
		Error(w, http.StatusNotFound, "Patch run not found")
		return
	}
	if !h.mayReboot(w, r, src.RebootPolicy) {
		return
	}
	raw, _ := json.Marshal(map[string]string{"schedule_override": override})
	web := r.WithContext(r.Context())
	web.Body, web.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	got := &webAnswer{header: http.Header{}}
	out := h.patching.retryRun(got, web, id)
	if out == nil {
		got.pass(w)
		return
	}
	apiscope.Note(r.Context(), "run_ids", []string{out.PatchRunID})
	answer := jobAnswer(src.HostID, out, false, nil)
	answer["retry_of"] = id
	JSON(w, http.StatusAccepted, answer)
}

// callJob runs the handler of a web page that ends work. A refusal is the answer of the request, and then ok is false.
func callJob(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, c WebCall) (answer map[string]json.RawMessage, ok bool) {
	got := &webAnswer{header: http.Header{}}
	if answer, ok = CallWeb(got, r, h, c); !ok {
		got.pass(w)
	}
	return answer, ok
}

// StopPatchRun handles POST /api/v1/api/patching/runs/{runId}/stop.
func (h *APIWritesHandler) StopPatchRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "runId")
	if !decodeJob(w, r, &struct{}{}, false) {
		return
	}
	if !isValidPatchUUID(id) {
		Error(w, http.StatusNotFound, "Patch run not found")
		return
	}
	if _, ok := callJob(w, r, h.patching.StopRun, WebCall{Params: map[string]string{"id": id}}); ok {
		JSON(w, http.StatusOK, map[string]any{"run_id": id, "status": "cancelled", "message": "Patch run stopped"})
	}
}

// RebootHost handles POST /api/v1/api/hosts/{hostId}/reboot.
func (h *APIWritesHandler) RebootHost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DelaySeconds *int    `json:"delay_seconds"`
		ScheduledAt  *string `json:"scheduled_at"`
		Reason       *string `json:"reason"`
	}
	if !decodeJob(w, r, &req, false) {
		return
	}
	got, ok := callJob(w, r, h.reboots.Reboot, WebCall{Params: map[string]string{"hostId": chi.URLParam(r, "hostId")}, Body: req})
	if !ok {
		return
	}
	var reboot map[string]any
	_ = json.Unmarshal(got["reboot"], &reboot)
	apiscope.Note(r.Context(), "reboot_id", reboot["id"])
	JSON(w, http.StatusAccepted, map[string]any{"reboot_id": reboot["id"], "host_id": reboot["host_id"], "status": reboot["status"],
		"delay_seconds": reboot["delay_seconds"], "scheduled_at": reboot["scheduled_at"], "message": "Reboot requested"})
}

// CancelReboot handles POST /api/v1/api/reboots/{rebootId}/cancel.
func (h *APIWritesHandler) CancelReboot(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "rebootId")
	if !decodeJob(w, r, &struct{}{}, false) {
		return
	}
	if !isValidPatchUUID(id) {
		Error(w, http.StatusNotFound, "Reboot not found")
		return
	}
	got, ok := callJob(w, r, h.reboots.Cancel, WebCall{Params: map[string]string{"rebootId": id}})
	if !ok {
		return
	}
	var reboot map[string]any
	_ = json.Unmarshal(got["reboot"], &reboot)
	message := "Reboot cancelled"
	if got["cancel_requested"] != nil {
		message = "The agent was asked to cancel the reboot"
	}
	JSON(w, http.StatusOK, map[string]any{"reboot_id": id, "status": reboot["status"], "cancel_requested": got["cancel_requested"] != nil, "message": message})
}
