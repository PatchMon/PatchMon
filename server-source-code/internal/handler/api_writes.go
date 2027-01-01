package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// APIWritesHandler answers the writes of the scoped API. It runs the handlers of the web pages as the credential's owner and
// answers with the fields of the scoped API.
type APIWritesHandler struct {
	reads      *APIReadsHandler
	hosts      *HostsHandler
	groups     *HostGroupsHandler
	compliance *ComplianceHandler
	alerts     *AlertsHandler
	docker     *DockerHandler
	patching   *PatchingHandler
	reboots    *HostRebootsHandler
	users      *store.UsersStore
	may        func(r *http.Request, resource, action string) bool
}

// NewAPIWritesHandler creates the handler for the writes of the scoped API. may says whether the credential also has a scope, because
// a write shows what is stored only to a credential that may read it.
func NewAPIWritesHandler(reads *APIReadsHandler, hosts *HostsHandler, groups *HostGroupsHandler, compliance *ComplianceHandler, alerts *AlertsHandler, docker *DockerHandler, patching *PatchingHandler, reboots *HostRebootsHandler, users *store.UsersStore, may func(r *http.Request, resource, action string) bool) *APIWritesHandler {
	return &APIWritesHandler{reads: reads, hosts: hosts, groups: groups, compliance: compliance, alerts: alerts, docker: docker, patching: patching, reboots: reboots, users: users, may: may}
}

type webAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (a *webAnswer) Header() http.Header { return a.header }

func (a *webAnswer) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
}

func (a *webAnswer) Write(b []byte) (int, error) {
	a.WriteHeader(http.StatusOK)
	return a.body.Write(b)
}

// WebCall is what a handler of a web page gets from the scoped API.
type WebCall struct {
	Params, Query map[string]string
	Body          any
}

// CallWeb runs the handler of a web page. A refusal is the answer of the request, and then ok is false.
func CallWeb(w http.ResponseWriter, r *http.Request, h http.HandlerFunc, c WebCall) (answer map[string]json.RawMessage, ok bool) {
	rctx := chi.NewRouteContext()
	for k, v := range c.Params {
		rctx.URLParams.Add(k, v)
	}
	req := r.Clone(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
	raw, err := json.Marshal(c.Body)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to handle the request")
		return nil, false
	}
	req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	query := url.Values{}
	for k, v := range c.Query {
		query.Set(k, v)
	}
	req.URL.RawQuery = query.Encode()
	got := &webAnswer{header: http.Header{}}
	h(got, req)
	if got.status >= http.StatusBadRequest {
		for _, name := range []string{"Content-Type", "Retry-After"} {
			if v := got.header.Get(name); v != "" {
				w.Header().Set(name, v)
			}
		}
		w.WriteHeader(got.status)
		_, _ = w.Write(got.body.Bytes())
		return nil, false
	}
	_ = json.Unmarshal(got.body.Bytes(), &answer)
	return answer, true
}

func refuseLimited(w http.ResponseWriter, message string) {
	JSON(w, http.StatusForbidden, map[string]string{"error": "Access denied", "message": message})
}

// groupsRefused refuses host groups outside those of a limited credential. need asks for at least one group.
func groupsRefused(w http.ResponseWriter, r *http.Request, sent []string, need bool) bool {
	allowed := apiscope.Groups(r.Context())
	if allowed == nil {
		return false
	}
	if need && len(sent) == 0 {
		refuseLimited(w, "This API key is limited to host groups, so the host must be in at least one of them")
		return true
	}
	if slices.ContainsFunc(sent, func(id string) bool { return !slices.Contains(allowed, id) }) {
		refuseLimited(w, "This API key is limited to other host groups")
		return true
	}
	return false
}

// CreateHost handles POST /api/v1/api/hosts.
func (h *APIWritesHandler) CreateHost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FriendlyName     string   `json:"friendly_name" max:"255"`
		HostGroupIDs     []string `json:"host_group_ids"`
		ExpectedPlatform *string  `json:"expected_platform" max:"100"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if groupsRefused(w, r, req.HostGroupIDs, true) {
		return
	}
	got, ok := CallWeb(w, r, h.hosts.Create, WebCall{Body: map[string]any{"friendly_name": req.FriendlyName, "hostGroupIds": req.HostGroupIDs, "expected_platform": req.ExpectedPlatform}})
	if !ok {
		return
	}
	var id string
	_ = json.Unmarshal(got["hostId"], &id)
	apiscope.Note(r.Context(), "host_id", id)
	host := map[string]any{"id": id, "friendly_name": req.FriendlyName, "host_group_ids": append([]string{}, eachOnce(req.HostGroupIDs)...)}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusCreated, map[string]any{"host": h.whole(r, id, host), "enrolment": map[string]any{"api_id": got["apiId"], "api_key": got["apiKey"]}})
}

// whole is the host with all fields for a credential that may read hosts, and otherwise changed.
func (h *APIWritesHandler) whole(r *http.Request, id string, changed map[string]any) map[string]any {
	if !h.may(r, "host", "get") {
		return changed
	}
	hosts, err := h.reads.Rows(r, store.APIHost(r.Context(), id))
	if err != nil || len(hosts) == 0 {
		return changed
	}
	groups, err := h.reads.Rows(r, store.APIGroupsOfHost(r.Context(), id))
	if err != nil {
		return changed
	}
	hosts[0]["host_groups"] = groups
	return hosts[0]
}

// EditHost handles PATCH /api/v1/api/hosts/{id}. A field that is not sent stays as it is, and a refused change changes nothing.
func (h *APIWritesHandler) EditHost(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req struct {
		FriendlyName *string         `json:"friendly_name" max:"255"`
		Notes        json.RawMessage `json:"notes" max:"65536"`
		HostGroupIDs *[]string       `json:"host_group_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	edit := store.HostEdit{FriendlyName: req.FriendlyName, SetNotes: len(req.Notes) > 0, GroupIDs: req.HostGroupIDs, Within: apiscope.Groups(r.Context())}
	if edit.SetNotes {
		if err := json.Unmarshal(req.Notes, &edit.Notes); err != nil {
			Error(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}
	switch {
	case edit.FriendlyName == nil && !edit.SetNotes && edit.GroupIDs == nil:
		Error(w, http.StatusBadRequest, "Send friendly_name, notes or host_group_ids")
		return
	case edit.FriendlyName != nil && *edit.FriendlyName == "":
		Error(w, http.StatusBadRequest, "friendly_name must not be empty")
		return
	case edit.Notes != nil && utf8.RuneCountInString(*edit.Notes) > 10000:
		Error(w, http.StatusBadRequest, "notes must have at most 10000 characters")
		return
	}
	changed := map[string]any{"id": id}
	if edit.GroupIDs != nil {
		groups := eachOnce(*edit.GroupIDs)
		edit.GroupIDs = &groups
		if groupsRefused(w, r, groups, true) {
			return
		}
		known, err := h.groups.hostGroups.Existing(r.Context(), groups)
		if h.reads.refused(w, r, err) {
			return
		}
		if len(known) < len(groups) {
			Error(w, http.StatusBadRequest, "One or more host groups not found")
			return
		}
		changed["host_group_ids"] = groups
	}
	if edit.FriendlyName != nil {
		changed["friendly_name"] = *edit.FriendlyName
	}
	if edit.SetNotes {
		changed["notes"] = edit.Notes
	}
	if h.reads.Missing(w, r, "Host not found", store.APIHostExists(r.Context(), id)) {
		return
	}
	err := h.hosts.editHost(r, id, edit)
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, store.ErrOutsideHostGroups), errors.Is(err, pgx.ErrNoRows):
		Error(w, http.StatusNotFound, "Host not found")
		return
	case writePolicyPermissionError(w, err):
		return
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		Error(w, http.StatusBadRequest, "The host or one of the host groups was deleted meanwhile. Nothing was changed")
		return
	case h.reads.refused(w, r, err):
		return
	}
	for _, field := range []string{"friendly_name", "host_group_ids"} {
		if v, ok := changed[field]; ok {
			apiscope.Note(r.Context(), field, v)
		}
	}
	if edit.SetNotes {
		apiscope.Note(r.Context(), "notes_changed", true)
	}
	JSON(w, http.StatusOK, map[string]any{"host": h.whole(r, id, changed)})
}

// RequestReport handles POST /api/v1/api/hosts/{hostId}/report.
func (h *APIWritesHandler) RequestReport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	if _, ok := CallWeb(w, r, h.hosts.FetchReport, WebCall{Params: map[string]string{"hostId": id}}); ok {
		JSON(w, http.StatusAccepted, map[string]any{"host_id": id, "message": "Report requested"})
	}
}

// UpdateAgent handles POST /api/v1/api/hosts/{hostId}/agent_update.
func (h *APIWritesHandler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	if got, ok := CallWeb(w, r, h.hosts.ForceAgentUpdate, WebCall{Params: map[string]string{"hostId": id}}); ok {
		JSON(w, http.StatusAccepted, map[string]any{"host_id": id, "job_id": got["jobId"], "message": "Agent update queued"})
	}
}

type apiGroupBody struct {
	Name        *string `json:"name" max:"255"`
	Description *string `json:"description" max:"2000"`
	Color       *string `json:"color" max:"50"`
}

func (h *APIWritesHandler) groupNameTaken(w http.ResponseWriter, r *http.Request, name *string, except string) bool {
	if name == nil {
		return false
	}
	same, err := h.reads.Rows(r, store.APIGroupsNamed(r.Context(), *name, except))
	if h.reads.refused(w, r, err) {
		return true
	}
	if len(same) > 0 {
		Error(w, http.StatusConflict, "A host group with this name already exists")
	}
	return len(same) > 0
}

// CreateHostGroup handles POST /api/v1/api/host_groups.
func (h *APIWritesHandler) CreateHostGroup(w http.ResponseWriter, r *http.Request) {
	var req apiGroupBody
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Name == nil || *req.Name == "" {
		Error(w, http.StatusBadRequest, "name is required")
		return
	}
	if h.groupNameTaken(w, r, req.Name, "") {
		return
	}
	got, ok := CallWeb(w, r, h.groups.Create, WebCall{Body: req})
	if !ok {
		return
	}
	var id string
	_ = json.Unmarshal(got["ID"], &id)
	apiscope.Note(r.Context(), "host_group_id", id)
	h.answerGroup(w, r, http.StatusCreated, id, req)
}

// answerGroup shows the whole group to a credential that may read host groups, and otherwise what was sent.
func (h *APIWritesHandler) answerGroup(w http.ResponseWriter, r *http.Request, status int, id string, sent apiGroupBody) {
	changed := map[string]any{"id": id}
	for field, v := range map[string]*string{"name": sent.Name, "description": sent.Description, "color": sent.Color} {
		if v != nil {
			changed[field] = *v
		}
	}
	if h.may(r, "host_group", "get") {
		if groups, err := h.reads.Rows(r, store.APIHostGroup(r.Context(), id)); err == nil && len(groups) > 0 {
			changed = groups[0]
		}
	}
	JSON(w, status, map[string]any{"host_group": changed})
}

// EditHostGroup handles PATCH /api/v1/api/host_groups/{groupId}. A field that is not sent stays as it is.
func (h *APIWritesHandler) EditHostGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "groupId")
	var req apiGroupBody
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Name != nil && *req.Name == "" {
		Error(w, http.StatusBadRequest, "name must not be empty")
		return
	}
	if h.groupNameTaken(w, r, req.Name, id) {
		return
	}
	if _, ok := CallWeb(w, r, h.groups.Update, WebCall{Params: map[string]string{"id": id}, Body: req}); ok {
		h.answerGroup(w, r, http.StatusOK, id, req)
	}
}

// DeleteHostGroup handles DELETE /api/v1/api/host_groups/{groupId}.
func (h *APIWritesHandler) DeleteHostGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "groupId")
	if _, ok := CallWeb(w, r, h.groups.Delete, WebCall{Params: map[string]string{"id": id}}); ok {
		JSON(w, http.StatusOK, map[string]any{"deleted": map[string]string{"id": id}})
	}
}

// StartComplianceScan handles POST /api/v1/api/hosts/{hostId}/compliance/scan. It never changes the host: remediation is not offered.
func (h *APIWritesHandler) StartComplianceScan(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	var req struct {
		ProfileType          string  `json:"profile_type" max:"100"`
		ProfileID            *string `json:"profile_id" max:"255"`
		FetchRemoteResources bool    `json:"fetch_remote_resources"`
	}
	if err := decodeJSON(r, &req); err != nil && r.ContentLength != 0 {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	got, ok := CallWeb(w, r, h.compliance.TriggerScan, WebCall{Params: map[string]string{"hostId": id},
		Body: map[string]any{"profile_type": req.ProfileType, "profile_id": req.ProfileID, "fetch_remote_resources": req.FetchRemoteResources}})
	if !ok {
		return
	}
	answer := map[string]any{"host_id": id, "job_id": got["jobId"], "message": "Compliance scan requested"}
	if h.may(r, "host", "get") {
		answer["agent_connected"], answer["message"] = got["agentConnected"], got["message"]
	}
	JSON(w, http.StatusAccepted, answer)
}

// CancelComplianceScan handles POST /api/v1/api/hosts/{hostId}/compliance/cancel.
func (h *APIWritesHandler) CancelComplianceScan(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	if got, ok := CallWeb(w, r, h.compliance.CancelScan, WebCall{Params: map[string]string{"hostId": id}}); ok {
		JSON(w, http.StatusOK, map[string]any{"host_id": id, "scans_cancelled": got["scansCancelled"], "message": got["message"]})
	}
}

var apiAlertActions = []string{"acknowledged", "investigating", "escalated", "silenced", "unsilenced", "done", "resolved"}

// ActOnAlert handles POST /api/v1/api/alerts/{alertId}/action.
func (h *APIWritesHandler) ActOnAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action" max:"50"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if !slices.Contains(apiAlertActions, req.Action) {
		JSON(w, http.StatusBadRequest, map[string]any{"error": "Unknown action", "actions": apiAlertActions})
		return
	}
	apiscope.Note(r.Context(), "action", req.Action)
	metadata := map[string]any{}
	if id, name := apiscope.CredentialOf(r.Context()); id != nil {
		metadata["api_credential_id"], metadata["api_credential_name"] = *id, truncateUTF8(*name, 255)
	}
	h.changeAlert(w, r, h.alerts.PerformAction, map[string]any{"action": req.Action, "metadata": metadata}, map[string]any{"last_action": req.Action})
}

// AssignAlert handles POST /api/v1/api/alerts/{alertId}/assign. Without a user the alert goes to the credential's owner.
func (h *APIWritesHandler) AssignAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UserID string `json:"user_id" max:"100"`
	}
	if err := decodeJSON(r, &req); err != nil && r.ContentLength != 0 {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.UserID == "" {
		if owner := requestUserID(r); owner != nil {
			req.UserID = *owner
		}
	}
	assignable, err := h.users.ListForAssignment(r.Context())
	if h.reads.refused(w, r, err) {
		return
	}
	known := false
	for i := range assignable {
		known = known || assignable[i].ID == req.UserID
	}
	if !known {
		Error(w, http.StatusBadRequest, "An alert cannot be assigned to this user")
		return
	}
	apiscope.Note(r.Context(), "assigned_to_user_id", req.UserID)
	h.changeAlert(w, r, h.alerts.Assign, map[string]any{"userId": req.UserID}, map[string]any{"assigned_to_user_id": req.UserID})
}

// UnassignAlert handles POST /api/v1/api/alerts/{alertId}/unassign.
func (h *APIWritesHandler) UnassignAlert(w http.ResponseWriter, r *http.Request) {
	h.changeAlert(w, r, h.alerts.Unassign, nil, map[string]any{"assigned_to_user_id": nil})
}

func (h *APIWritesHandler) changeAlert(w http.ResponseWriter, r *http.Request, change http.HandlerFunc, body any, changed map[string]any) {
	id := chi.URLParam(r, "alertId")
	if h.reads.Missing(w, r, "Alert not found", store.APIAlertExists(r.Context(), id)) {
		return
	}
	if _, ok := CallWeb(w, r, change, WebCall{Params: map[string]string{"id": id}, Body: body}); !ok {
		return
	}
	if h.may(r, "alert", "get") {
		h.reads.Alert(w, r)
		return
	}
	changed["id"] = id
	JSON(w, http.StatusOK, changed)
}

// CheckDockerImages handles POST /api/v1/api/docker/image_checks.
func (h *APIWritesHandler) CheckDockerImages(w http.ResponseWriter, r *http.Request) {
	got, ok := CallWeb(w, r, h.docker.RunImageChecks, WebCall{})
	if !ok {
		return
	}
	answer := map[string]any{"hosts_asked": got["queued"]}
	if h.may(r, "docker", "get") {
		answer["hosts_offline"] = got["skipped_offline"]
	}
	JSON(w, http.StatusAccepted, answer)
}

// CheckHostDockerImages handles POST /api/v1/api/hosts/{hostId}/docker/image_check.
func (h *APIWritesHandler) CheckHostDockerImages(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "hostId")
	if _, ok := CallWeb(w, r, h.hosts.DockerImageCheck, WebCall{Params: map[string]string{"hostId": id}}); ok {
		JSON(w, http.StatusAccepted, map[string]any{"host_id": id, "message": "Image check requested"})
	}
}

// PatchPreview handles GET /api/v1/api/hosts/{hostId}/patching/preview.
func (h *APIWritesHandler) PatchPreview(w http.ResponseWriter, r *http.Request) {
	h.forHost(w, r, h.patching.PreviewRun)
}

// PatchPreflight handles GET /api/v1/api/hosts/{hostId}/patching/preflight.
func (h *APIWritesHandler) PatchPreflight(w http.ResponseWriter, r *http.Request) {
	h.forHost(w, r, h.patching.Preflight)
}

func (h *APIWritesHandler) forHost(w http.ResponseWriter, r *http.Request, read http.HandlerFunc) {
	if got, ok := CallWeb(w, r, read, WebCall{Query: map[string]string{"host_id": chi.URLParam(r, "hostId")}}); ok {
		JSON(w, http.StatusOK, got)
	}
}
