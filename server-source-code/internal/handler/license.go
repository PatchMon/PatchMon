package handler

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const licenseUploadLimit = 16 << 10

// LicenseHandler serves the /license API.
type LicenseHandler struct {
	svc         *license.Service
	settings    *store.SettingsStore
	permissions *store.PermissionsStore
	users       *store.UsersStore
	cfg         *config.Config
	log         *slog.Logger
}

// NewLicenseHandler creates the licence handler.
func NewLicenseHandler(svc *license.Service, settings *store.SettingsStore, permissions *store.PermissionsStore, log *slog.Logger) *LicenseHandler {
	return &LicenseHandler{svc: svc, settings: settings, permissions: permissions, log: log}
}

// WithUsers lets the entitlements tell staff that client logins were once in use.
func (h *LicenseHandler) WithUsers(users *store.UsersStore) *LicenseHandler {
	h.users = users
	return h
}

// WithConfig lets the entitlements tell staff what keeps licensed workspaces off.
func (h *LicenseHandler) WithConfig(cfg *config.Config) *LicenseHandler {
	h.cfg = cfg
	return h
}

func (h *LicenseHandler) ownWorkspacesNeed(r *http.Request, msp license.ModuleState) string {
	if (msp != license.ModuleActive && msp != license.ModuleReadOnly) || h.cfg == nil || h.cfg.MSPWorkspacesOff || hostctx.KindOf(r.Context()) != hostctx.KindPlain ||
		(!h.can(r, "can_view_fleet") && !h.can(r, "can_manage_fleet") && !h.can(r, "can_view_users")) {
		return ""
	}
	if msp == license.ModuleReadOnly {
		if h.svc.Entitlements(r.Context()).Licence.Reason == license.ReasonClockRollback {
			return license.NeedsClock
		}
		return license.NeedsLicence
	}
	settings, _ := h.settings.GetFirst(r.Context())
	if slices.Contains(middleware.ParseOrigins(config.ResolveConfig(r.Context(), h.cfg, settings).CORSOrigin), "*") {
		return license.NeedsOrigins
	}
	return license.NeedsRestart
}

func (h *LicenseHandler) writeErr(w http.ResponseWriter, err error) {
	var fe *license.FlowError
	if errors.As(err, &fe) {
		body := map[string]any{"error": fe.Message, "code": fe.Code}
		for k, v := range fe.Extra {
			body[k] = v
		}
		JSON(w, fe.Status, body)
		return
	}
	if h.log != nil {
		h.log.Error("licence request failed", "error", err)
	}
	JSON(w, http.StatusInternalServerError, map[string]string{"error": "Licence request failed", "code": "internal_error"})
}

func (h *LicenseHandler) writeStatus(w http.ResponseWriter, r *http.Request, code int) {
	if inWorkspace(r.Context()) {
		JSON(w, code, map[string]*string{"provided_by": h.svc.Provider(r.Context())})
		return
	}
	st, err := h.svc.Status(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	JSON(w, code, st)
}

func userID(r *http.Request) string {
	v, _ := r.Context().Value(middleware.UserIDKey).(string)
	return v
}

func (h *LicenseHandler) can(r *http.Request, permission string) bool {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if role == "" || h.permissions == nil {
		return false
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil || p == nil {
		return role == "admin" || role == "superadmin"
	}
	return middleware.HasPermission(p, permission)
}

// Entitlements handles GET /license/entitlements.
func (h *LicenseHandler) Entitlements(w http.ResponseWriter, r *http.Request) {
	out := h.svc.View(r.Context(), h.can(r, "can_manage_license"))
	if h.users != nil && h.can(r, "can_view_users") {
		had, err := h.users.HadClients(r.Context())
		if err != nil && h.log != nil {
			h.log.Warn("licence: could not tell whether client logins were in use", "error", err)
		}
		out.HadClients = had
		if hostctx.KindOf(r.Context()) == hostctx.KindMain {
			out.OwnWorkspaces = true
			if out.HasWorkspaces, err = h.users.HasWorkspaces(r.Context()); err != nil && h.log != nil {
				h.log.Warn("licence: could not tell whether this server has workspaces", "error", err)
			}
		}
	}
	out.OwnWorkspacesNeed = h.ownWorkspacesNeed(r, out.Modules["msp"])
	JSON(w, http.StatusOK, out)
}

func (h *LicenseHandler) Support(w http.ResponseWriter, r *http.Request) {
	tier, err := h.svc.SupportTier(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]*string{"support_tier": tier})
}

// Status handles GET /license/status.
func (h *LicenseHandler) Status(w http.ResponseWriter, r *http.Request) {
	h.writeStatus(w, r, http.StatusOK)
}

// Reach handles GET /license/reach.
func (h *LicenseHandler) Reach(w http.ResponseWriter, r *http.Request) {
	state, err := h.svc.Reach(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]license.ReachState{"state": state})
}

// Activate handles POST /license/activate.
func (h *LicenseHandler) Activate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LicenceKey string `json:"licence_key"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := h.svc.Activate(r.Context(), userID(r), req.LicenceKey); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// Upload handles POST /license/upload with JSON {licence} or a multipart file.
func (h *LicenseHandler) Upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, licenseUploadLimit+4096)
	var text string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		f, _, err := r.FormFile("file")
		if err != nil {
			Error(w, http.StatusBadRequest, "Licence file is required")
			return
		}
		defer func() { _ = f.Close() }()
		b, err := io.ReadAll(io.LimitReader(f, licenseUploadLimit+1))
		if err != nil || len(b) > licenseUploadLimit {
			Error(w, http.StatusRequestEntityTooLarge, "Licence file is larger than 16 KiB")
			return
		}
		text = string(b)
	} else {
		var req struct {
			Licence string `json:"licence"`
		}
		if err := decodeJSON(r, &req); err != nil {
			Error(w, http.StatusBadRequest, "Invalid request body")
			return
		}
		if len(req.Licence) > licenseUploadLimit {
			Error(w, http.StatusRequestEntityTooLarge, "Licence file is larger than 16 KiB")
			return
		}
		text = req.Licence
	}
	if err := h.svc.Upload(r.Context(), userID(r), text); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// Refresh handles POST /license/refresh.
func (h *LicenseHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Refresh(r.Context()); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// Release handles POST /license/release.
func (h *LicenseHandler) Release(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LocalOnly bool `json:"local_only"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			Error(w, http.StatusBadRequest, "Invalid request body")
			return
		}
	}
	if err := h.svc.Release(r.Context(), userID(r), req.LocalOnly); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// StartTrial handles POST /license/trial.
func (h *LicenseHandler) StartTrial(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	out, err := h.svc.StartTrial(r.Context(), userID(r), req.Email)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	JSON(w, http.StatusAccepted, out)
}

// VerifyTrial handles POST /license/trial/verify.
func (h *LicenseHandler) VerifyTrial(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := h.svc.VerifyTrial(r.Context(), userID(r), req.Code); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// RedeemClaim handles POST /license/claim.
func (h *LicenseHandler) RedeemClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code    string `json:"code"`
		Entered bool   `json:"entered"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := h.svc.RedeemClaim(r.Context(), userID(r), req.Code, req.Entered); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// InspectClaim handles POST /license/claim/inspect.
func (h *LicenseHandler) InspectClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code    string `json:"code"`
		Entered bool   `json:"entered"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	info, err := h.svc.InspectClaim(r.Context(), req.Code, req.Entered)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	JSON(w, http.StatusOK, info)
}

// CancelTrial handles POST /license/trial/cancel.
func (h *LicenseHandler) CancelTrial(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.CancelTrial(r.Context(), userID(r)); err != nil {
		h.writeErr(w, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}

// RequestFile handles GET /license/request-file.
func (h *LicenseHandler) RequestFile(w http.ResponseWriter, r *http.Request) {
	hostname := hostctx.TenantHostKey(r.Context())
	if hostname == "" && h.settings != nil {
		if s, _ := h.settings.GetFirst(r.Context()); s != nil {
			if u, err := url.Parse(s.ServerURL); err == nil {
				hostname = u.Hostname()
			}
		}
	}
	rf, err := h.svc.BuildRequestFile(r.Context(), hostname)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="patchmon-licence-request-`+rf.InstallID+`.json"`)
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, rf)
}

func (h *LicenseHandler) writePlatformErr(w http.ResponseWriter, r *http.Request, err error) {
	var fe *license.FlowError
	if errors.As(err, &fe) && fe.Code != "unknown_context" {
		source, id := h.svc.Held(r.Context())
		extra := map[string]any{"source": source, "licence_id": id}
		for k, v := range fe.Extra {
			extra[k] = v
		}
		err = &license.FlowError{Status: fe.Status, Code: fe.Code, Message: fe.Message, Extra: extra}
	}
	h.writeErr(w, err)
}

func platformHostKnown(r *http.Request) bool {
	return strings.TrimSpace(hostctx.ForwardedHost(r)) != "" && hostctx.EntryFromContext(r.Context()) != nil
}

func writeUnknownContext(w http.ResponseWriter) {
	JSON(w, http.StatusNotFound, map[string]string{"error": "No context matches this host", "code": "unknown_context"})
}

// InternalKey handles POST /internal/license/key from the platform.
func (h *LicenseHandler) InternalKey(w http.ResponseWriter, r *http.Request) {
	if !platformHostKnown(r) {
		writeUnknownContext(w)
		return
	}
	var req struct {
		Key             string  `json:"key"`
		LicenceKey      string  `json:"licence_key"`
		ExpectLicenceID *string `json:"expect_licence_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		h.writePlatformErr(w, r, &license.FlowError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "Invalid request body"})
		return
	}
	if req.ExpectLicenceID == nil {
		h.writePlatformErr(w, r, &license.FlowError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "expect_licence_id is required (\"\" expects no licence)"})
		return
	}
	key := req.Key
	if key == "" {
		key = req.LicenceKey
	}
	if err := h.svc.Provision(r.Context(), key, *req.ExpectLicenceID); err != nil {
		h.writePlatformErr(w, r, err)
		return
	}
	h.writeStatus(w, r, http.StatusAccepted)
}

// InternalRefresh handles POST /internal/license/refresh from the platform.
func (h *LicenseHandler) InternalRefresh(w http.ResponseWriter, r *http.Request) {
	if !platformHostKnown(r) {
		writeUnknownContext(w)
		return
	}
	if err := h.svc.PlatformRefresh(r.Context()); err != nil {
		h.writePlatformErr(w, r, err)
		return
	}
	h.writeStatus(w, r, http.StatusOK)
}
