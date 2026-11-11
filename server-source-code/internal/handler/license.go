package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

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
	log         *slog.Logger
}

// NewLicenseHandler creates the licence handler.
func NewLicenseHandler(svc *license.Service, settings *store.SettingsStore, permissions *store.PermissionsStore, log *slog.Logger) *LicenseHandler {
	return &LicenseHandler{svc: svc, settings: settings, permissions: permissions, log: log}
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

func (h *LicenseHandler) canManage(r *http.Request) bool {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if role == "" || h.permissions == nil {
		return false
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil || p == nil {
		return role == "admin" || role == "superadmin"
	}
	return p.CanManageLicense
}

// Entitlements handles GET /license/entitlements.
func (h *LicenseHandler) Entitlements(w http.ResponseWriter, r *http.Request) {
	JSON(w, http.StatusOK, h.svc.View(r.Context(), h.canManage(r)))
}

// Status handles GET /license/status.
func (h *LicenseHandler) Status(w http.ResponseWriter, r *http.Request) {
	h.writeStatus(w, r, http.StatusOK)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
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
