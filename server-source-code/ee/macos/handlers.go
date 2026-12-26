package macos

import (
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"
)

func decodeJSON(r *http.Request, v any) error {
	return jsonlimit.NewDecoder(r).Decode(v)
}

// enrollmentCode handles POST /api/v1/hosts/{hostId}/enrollment-code.
// The server only holds the API key hash, so the caller supplies the plaintext key it was shown.
func enrollmentCode(w http.ResponseWriter, r *http.Request, d handler.MacOSDeps) {
	ctx := r.Context()
	if d.Bootstrap == nil {
		handler.Error(w, http.StatusServiceUnavailable, "Bootstrap service unavailable")
		return
	}
	var req struct {
		APIKey   string `json:"api_key"`
		MacTools bool   `json:"mac_tools"`
	}
	if err := decodeJSON(r, &req); err != nil || req.APIKey == "" {
		handler.Error(w, http.StatusBadRequest, "api_key is required")
		return
	}
	host, err := d.Hosts.GetByID(ctx, chi.URLParam(r, "hostId"))
	if err != nil || host == nil {
		handler.Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if ok, err := util.VerifyAPIKey(req.APIKey, host.ApiKey); err != nil || !ok {
		handler.Error(w, http.StatusBadRequest, "API key does not match this host")
		return
	}
	token, err := d.Bootstrap.GenerateToken(ctx, host.ApiID, req.APIKey)
	if err != nil {
		d.Log.Error("enrollment code: bootstrap token generation failed", "host_id", host.ID, "error", err)
		handler.Error(w, http.StatusInternalServerError, "Failed to generate bootstrap token")
		return
	}
	serverURL, skipSSLVerify := agentServerSettings(r, d.Settings)
	code, err := encodeEnrollmentCode(enrollmentCodePayload{URL: serverURL, Token: token, SkipSSLVerify: skipSSLVerify, MacTools: req.MacTools})
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to build enrollment code")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	handler.JSON(w, http.StatusOK, map[string]interface{}{
		"code":       code,
		"expires_at": time.Now().Add(store.BootstrapTokenTTL).UTC(),
	})
}

// profile handles POST /api/v1/auto-enrollment/tokens/{tokenId}/macos-profile.
// The token secret is stored hashed, so the caller supplies it and it is verified, never stored.
func profile(w http.ResponseWriter, r *http.Request, d handler.MacOSDeps) {
	ctx := r.Context()
	var req struct {
		Secret          string `json:"secret"`
		LockEnrolment   bool   `json:"lock_enrolment"`
		InstallMacTools bool   `json:"install_mac_tools"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Secret == "" {
		handler.Error(w, http.StatusBadRequest, "secret is required")
		return
	}
	token, err := d.Tokens.GetRaw(ctx, chi.URLParam(r, "tokenId"))
	if err != nil {
		handler.Error(w, http.StatusNotFound, "Token not found")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(token.TokenSecret), []byte(req.Secret)); err != nil {
		handler.Error(w, http.StatusBadRequest, "Secret does not match this token")
		return
	}
	if !isDirectHostToken(token.Metadata) {
		handler.Error(w, http.StatusBadRequest, "macOS profiles can only be generated for direct-host auto-enrolment tokens")
		return
	}
	if !token.IsActive || (token.ExpiresAt.Valid && token.ExpiresAt.Time.Before(time.Now())) {
		handler.Error(w, http.StatusBadRequest, "Token is inactive or expired")
		return
	}
	serverURL, skipSSLVerify := agentServerSettings(r, d.Settings)
	body, err := buildMacOSProfile(macOSProfileParams{
		TokenID:         token.ID,
		TokenName:       token.TokenName,
		ServerURL:       serverURL,
		TokenKey:        token.TokenKey,
		TokenSecret:     req.Secret,
		SkipSSLVerify:   skipSSLVerify,
		LockEnrolment:   req.LockEnrolment,
		InstallMacTools: req.InstallMacTools,
	})
	if err != nil {
		if d.Log != nil {
			d.Log.Error("macOS profile build failed", "token_id", token.ID, "error", err)
		}
		handler.Error(w, http.StatusInternalServerError, "Failed to build profile")
		return
	}
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", `attachment; filename="PatchMonAgent.mobileconfig"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
