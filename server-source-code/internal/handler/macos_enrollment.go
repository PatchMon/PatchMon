package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

const macOSAgentLabel = "net.patchmon.agent"

var macOSProfileNamespace = uuid.NewSHA1(uuid.NameSpaceDNS, []byte("macos-profile.agent.patchmon.net"))

func agentServerSettings(ctx context.Context, settings *store.SettingsStore) (serverURL string, skipSSLVerify bool) {
	serverURL = "http://localhost:3001"
	if settings == nil {
		return serverURL, false
	}
	if s, _ := settings.GetFirst(ctx); s != nil {
		if s.ServerURL != "" {
			serverURL = s.ServerURL
		}
		skipSSLVerify = s.IgnoreSSLSelfSigned
	}
	return serverURL, skipSSLVerify
}

type enrollmentCodePayload struct {
	URL           string `json:"url"`
	Token         string `json:"token"`
	SkipSSLVerify bool   `json:"skip_ssl_verify"`
	MacTools      bool   `json:"mac_tools"`
}

// EnrollmentCode handles POST /api/v1/hosts/{hostId}/enrollment-code.
// The server only holds the API key hash, so the caller supplies the plaintext key it was shown.
func (h *InstallHandler) EnrollmentCode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !macOSAgentsEnabled(ctx) {
		writeMacOSAgentsDisabled(w)
		return
	}
	if h.bootstrap == nil {
		Error(w, http.StatusServiceUnavailable, "Bootstrap service unavailable")
		return
	}
	var req struct {
		APIKey   string `json:"api_key"`
		MacTools bool   `json:"mac_tools"`
	}
	if err := decodeJSON(r, &req); err != nil || req.APIKey == "" {
		Error(w, http.StatusBadRequest, "api_key is required")
		return
	}
	host, err := h.hosts.GetByID(ctx, chi.URLParam(r, "hostId"))
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if ok, err := util.VerifyAPIKey(req.APIKey, host.ApiKey); err != nil || !ok {
		Error(w, http.StatusBadRequest, "API key does not match this host")
		return
	}
	token, err := h.bootstrap.GenerateToken(ctx, host.ApiID, req.APIKey)
	if err != nil {
		h.log.Error("enrollment code: bootstrap token generation failed", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to generate bootstrap token")
		return
	}
	serverURL, skipSSLVerify := agentServerSettings(ctx, h.settings)
	code, err := encodeEnrollmentCode(enrollmentCodePayload{URL: serverURL, Token: token, SkipSSLVerify: skipSSLVerify, MacTools: req.MacTools})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to build enrollment code")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, map[string]interface{}{
		"code":       code,
		"expires_at": time.Now().Add(store.BootstrapTokenTTL).UTC(),
	})
}

func encodeEnrollmentCode(p enrollmentCodePayload) (string, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// MacOSProfile handles POST /api/v1/auto-enrollment/tokens/{tokenId}/macos-profile.
// The token secret is stored hashed, so the caller supplies it and it is verified, never stored.
func (h *AutoEnrollmentHandler) MacOSProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !macOSAgentsEnabled(ctx) {
		writeMacOSAgentsDisabled(w)
		return
	}
	var req struct {
		Secret          string `json:"secret"`
		LockEnrolment   bool   `json:"lock_enrolment"`
		InstallMacTools bool   `json:"install_mac_tools"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Secret == "" {
		Error(w, http.StatusBadRequest, "secret is required")
		return
	}
	token, err := h.tokens.GetRaw(ctx, chi.URLParam(r, "tokenId"))
	if err != nil {
		Error(w, http.StatusNotFound, "Token not found")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(token.TokenSecret), []byte(req.Secret)); err != nil {
		Error(w, http.StatusBadRequest, "Secret does not match this token")
		return
	}
	if !isDirectHostToken(token.Metadata) {
		Error(w, http.StatusBadRequest, "macOS profiles can only be generated for direct-host auto-enrolment tokens")
		return
	}
	if !token.IsActive || (token.ExpiresAt.Valid && token.ExpiresAt.Time.Before(time.Now())) {
		Error(w, http.StatusBadRequest, "Token is inactive or expired")
		return
	}
	serverURL, skipSSLVerify := agentServerSettings(ctx, h.settings)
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
		if h.log != nil {
			h.log.Error("macOS profile build failed", "token_id", token.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to build profile")
		return
	}
	w.Header().Set("Content-Type", "application/x-apple-aspen-config")
	w.Header().Set("Content-Disposition", `attachment; filename="PatchMonAgent.mobileconfig"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func isDirectHostToken(metadata []byte) bool {
	var meta struct {
		IntegrationType string `json:"integration_type"`
	}
	return json.Unmarshal(metadata, &meta) == nil && meta.IntegrationType == "direct-host"
}

type macOSProfileParams struct {
	TokenID         string
	TokenName       string
	ServerURL       string
	TokenKey        string
	TokenSecret     string
	SkipSSLVerify   bool
	LockEnrolment   bool
	InstallMacTools bool
}

type plistEntry struct {
	Key   string
	Value interface{}
}

type plistDict []plistEntry

func macOSProfileUUID(tokenID, part string) string {
	return uuid.NewSHA1(macOSProfileNamespace, []byte(tokenID+"/"+part)).String()
}

func buildMacOSProfile(p macOSProfileParams) ([]byte, error) {
	baseID := macOSAgentLabel + ".profile." + p.TokenID
	settings := plistDict{
		{"ServerURL", p.ServerURL},
		{"AutoEnrollKey", p.TokenKey},
		{"AutoEnrollSecret", p.TokenSecret},
		{"SkipSSLVerify", p.SkipSSLVerify},
	}
	if p.LockEnrolment {
		settings = append(settings, plistEntry{"EnrolmentLocked", true})
	}
	if p.InstallMacTools {
		settings = append(settings, plistEntry{"InstallMacTools", true})
	}
	prefs := plistDict{
		{"PayloadType", "com.apple.ManagedClient.preferences"},
		{"PayloadVersion", 1},
		{"PayloadIdentifier", baseID + ".preferences"},
		{"PayloadUUID", macOSProfileUUID(p.TokenID, "preferences")},
		{"PayloadDisplayName", "PatchMon Agent settings"},
		{"PayloadContent", plistDict{
			{macOSAgentLabel, plistDict{
				{"Forced", []interface{}{
					plistDict{{"mcx_preference_settings", settings}},
				}},
			}},
		}},
	}
	loginItems := plistDict{
		{"PayloadType", "com.apple.servicemanagement"},
		{"PayloadVersion", 1},
		{"PayloadIdentifier", baseID + ".servicemanagement"},
		{"PayloadUUID", macOSProfileUUID(p.TokenID, "servicemanagement")},
		{"PayloadDisplayName", "PatchMon Agent background service"},
		{"Rules", []interface{}{
			plistDict{
				{"RuleType", "Label"},
				{"RuleValue", macOSAgentLabel},
				{"Comment", "PatchMon Agent"},
			},
		}},
	}
	profile := plistDict{
		{"PayloadContent", []interface{}{prefs, loginItems}},
		{"PayloadDescription", "Enrols this Mac with PatchMon using an auto-enrolment token."},
		{"PayloadDisplayName", "PatchMon Agent (" + p.TokenName + ")"},
		{"PayloadIdentifier", baseID},
		{"PayloadOrganization", "PatchMon"},
		{"PayloadScope", "System"},
		{"PayloadType", "Configuration"},
		{"PayloadUUID", macOSProfileUUID(p.TokenID, "profile")},
		{"PayloadVersion", 1},
	}

	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	if err := writePlistValue(&b, profile); err != nil {
		return nil, err
	}
	b.WriteString("</plist>\n")
	return b.Bytes(), nil
}

func writePlistValue(b *bytes.Buffer, v interface{}) error {
	switch val := v.(type) {
	case string:
		return writePlistElement(b, "string", val)
	case int:
		b.WriteString("<integer>" + strconv.Itoa(val) + "</integer>\n")
	case bool:
		if val {
			b.WriteString("<true/>\n")
		} else {
			b.WriteString("<false/>\n")
		}
	case plistDict:
		b.WriteString("<dict>\n")
		for _, e := range val {
			if err := writePlistElement(b, "key", e.Key); err != nil {
				return err
			}
			if err := writePlistValue(b, e.Value); err != nil {
				return err
			}
		}
		b.WriteString("</dict>\n")
	case []interface{}:
		b.WriteString("<array>\n")
		for _, item := range val {
			if err := writePlistValue(b, item); err != nil {
				return err
			}
		}
		b.WriteString("</array>\n")
	default:
		return fmt.Errorf("plist: unsupported type %T", v)
	}
	return nil
}

func writePlistElement(b *bytes.Buffer, tag, text string) error {
	b.WriteString("<" + tag + ">")
	if err := xml.EscapeText(b, []byte(text)); err != nil {
		return err
	}
	b.WriteString("</" + tag + ">\n")
	return nil
}
