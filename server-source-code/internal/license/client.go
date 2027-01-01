package license

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

// Config is the process-wide licence configuration, read from the environment only.
type Config struct {
	ServerURL      string
	Online         bool
	File           string
	UpgradeURL     string
	AdminMode      bool
	MultiContext   bool
	ProductVersion string
	allowLocalHTTP bool

	CVEAPIKeySet bool
	CVEAPIURLSet bool

	ReadOnlyRemoval     bool
	ReadOnlyRemovalDays int
	ReadOnlyWarningDays int
}

// Defaults for hosts that are read-only because the context is over its host limit.
const (
	DefaultReadOnlyRemovalDays = 30
	DefaultReadOnlyWarningDays = 7
)

func envDays(key string, def, lo, hi int) int {
	v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || v < lo || v > hi {
		return def
	}
	return v
}

// ConfigFromEnv reads PATCHMON_LICENSE_* variables.
func ConfigFromEnv(adminMode, multiContext bool, version string) Config {
	c := Config{
		ServerURL:      serverURLFromEnv(),
		Online:         !strings.EqualFold(strings.TrimSpace(os.Getenv("PATCHMON_LICENSE_ONLINE")), "off"),
		File:           strings.TrimSpace(os.Getenv("PATCHMON_LICENSE_FILE")),
		UpgradeURL:     strings.TrimSpace(os.Getenv("PATCHMON_LICENSE_UPGRADE_URL")),
		AdminMode:      adminMode,
		MultiContext:   multiContext,
		ProductVersion: version,
		allowLocalHTTP: devBuild,

		CVEAPIKeySet: strings.TrimSpace(os.Getenv("CVEAPI_API_KEY")) != "",
		CVEAPIURLSet: strings.TrimSpace(os.Getenv("CVEAPI_URL")) != "",

		ReadOnlyRemoval:     strings.EqualFold(strings.TrimSpace(os.Getenv("PATCHMON_LICENSE_READ_ONLY_REMOVAL")), "on"),
		ReadOnlyRemovalDays: envDays("PATCHMON_LICENSE_READ_ONLY_REMOVAL_DAYS", DefaultReadOnlyRemovalDays, 1, 3650),
	}
	c.ReadOnlyWarningDays = envDays("PATCHMON_LICENSE_READ_ONLY_WARNING_DAYS", min(DefaultReadOnlyWarningDays, c.ReadOnlyRemovalDays), 0, c.ReadOnlyRemovalDays)
	if c.MultiContext {
		c.File = ""
	}
	return c
}

// DefaultServerURL is the PatchMon licence service used when PATCHMON_LICENSE_SERVER_URL is unset.
const DefaultServerURL = "https://license.verify.patchmon.cloud"

func serverURLFromEnv() string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv("PATCHMON_LICENSE_SERVER_URL")), "/"); v != "" {
		return v
	}
	return DefaultServerURL
}

// OnlineAvailable reports whether online licence calls are allowed and configured.
func (c Config) OnlineAvailable() bool {
	return c.Online && c.serverURLValid()
}

func (c Config) serverURLValid() bool {
	u, err := url.Parse(c.ServerURL)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	return c.allowLocalHTTP && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

const maxResponseBytes = 1 << 20

type client struct {
	cfg  Config
	http *http.Client
}

func newClient(cfg Config) *client {
	var hc *http.Client
	if cfg.allowLocalHTTP {
		hc = &http.Client{Timeout: 20 * time.Second}
	} else {
		hc = netguard.OperatorClient(20 * time.Second)
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{cfg: cfg, http: hc}
}

type usageBody struct {
	ActiveHosts30d int            `json:"active_hosts_30d"`
	TotalHosts     int            `json:"total_hosts"`
	ActiveUsers    int            `json:"active_users"`
	ByPlatform     map[string]int `json:"active_hosts_by_platform,omitempty"`
	ByModule       map[string]int `json:"by_module,omitempty"`

	ReadOnlyHosts     int    `json:"read_only_hosts,omitempty"`
	ReadOnlySince     string `json:"read_only_since,omitempty"`
	ReadOnlyWarningAt string `json:"read_only_warning_at,omitempty"`
	ReadOnlyRemovalAt string `json:"read_only_removal_at,omitempty"`
}

type installDescriptor struct {
	InstallID           string     `json:"install_id"`
	InstallFingerprint  string     `json:"install_fingerprint"`
	ProductVersion      string     `json:"product_version"`
	AcceptedKids        []string   `json:"accepted_kids"`
	AcceptedDocVersions []int      `json:"accepted_doc_versions"`
	Usage               *usageBody `json:"usage,omitempty"`
}

type signedLicence struct {
	Token string `json:"token"`
}

// Notice is an advisory message from the licence server.
type Notice struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

type activationResponse struct {
	ActivationID    string        `json:"activation_id"`
	ActivationToken string        `json:"activation_token"`
	Licence         signedLicence `json:"licence"`
	RefreshAfter    time.Time     `json:"refresh_after"`
	Notices         []Notice      `json:"notices"`
	SupportTier     string        `json:"support_tier"`
}

type claimRedeemResponse struct {
	activationResponse
	LicenceKey string `json:"licence_key"`
}

type trialAccepted struct {
	TrialRequestID        string    `json:"trial_request_id"`
	VerificationExpiresAt time.Time `json:"verification_expires_at"`
	CodeLength            int       `json:"code_length"`
}

type trialVerifyResponse struct {
	Mode            string        `json:"mode"`
	Licence         signedLicence `json:"licence"`
	ActivationID    string        `json:"activation_id"`
	ActivationToken string        `json:"activation_token"`
	RefreshAfter    time.Time     `json:"refresh_after"`
}

type serverError struct {
	Status            int
	Code              string
	Reason            string
	AttemptsRemaining *int
	RetryAfter        time.Duration
}

func (e *serverError) Error() string {
	return fmt.Sprintf("licence server returned %d %s", e.Status, e.Code)
}

var (
	errUnreachable  = errors.New("licence server unreachable")
	errServerFailed = fmt.Errorf("%w: server error", errUnreachable)
)

func (c *client) post(ctx context.Context, path, bearer string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.ServerURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon/"+c.cfg.ProductVersion)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	if len(raw) > maxResponseBytes {
		return fmt.Errorf("%w: response too large", errServerFailed)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out == nil || len(raw) == 0 {
			return nil
		}
		return json.Unmarshal(raw, out)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("%w: unexpected redirect", errServerFailed)
	}
	se := &serverError{Status: resp.StatusCode}
	var p struct {
		Code              string `json:"code"`
		Reason            string `json:"reason"`
		AttemptsRemaining *int   `json:"attempts_remaining"`
	}
	if json.Unmarshal(raw, &p) == nil {
		se.Code, se.Reason, se.AttemptsRemaining = p.Code, p.Reason, p.AttemptsRemaining
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil {
			se.RetryAfter = time.Duration(secs) * time.Second
		}
	}
	if se.Code == "" && resp.StatusCode >= 500 {
		return fmt.Errorf("%w: status %d", errServerFailed, resp.StatusCode)
	}
	return se
}

func (c *client) activate(ctx context.Context, key string, d installDescriptor) (*activationResponse, error) {
	var out activationResponse
	err := c.post(ctx, "/v1/activate", "", map[string]any{"licence_key": key, "install": d}, &out)
	return &out, err
}

func (c *client) redeemClaim(ctx context.Context, code string, d installDescriptor) (*claimRedeemResponse, error) {
	var out claimRedeemResponse
	err := c.post(ctx, "/v1/claims/redeem", "", struct {
		Code string `json:"code"`
		installDescriptor
	}{code, d}, &out)
	return &out, err
}

func (c *client) inspectClaim(ctx context.Context, code, installID string) (*ClaimInfo, error) {
	var out ClaimInfo
	err := c.post(ctx, "/v1/claims/inspect", "", map[string]string{"code": code, "install_id": installID}, &out)
	return &out, err
}

func (c *client) refresh(ctx context.Context, token string, d installDescriptor) (*activationResponse, error) {
	var out activationResponse
	err := c.post(ctx, "/v1/refresh", token, map[string]any{"install": d}, &out)
	return &out, err
}

func (c *client) release(ctx context.Context, token, installID string) error {
	return c.post(ctx, "/v1/release", token, map[string]any{"install_id": installID, "reason": "Removed in PatchMon"}, nil)
}

func (c *client) startTrial(ctx context.Context, email string, d installDescriptor) (*trialAccepted, error) {
	var out trialAccepted
	err := c.post(ctx, "/v1/trial-requests", "", map[string]any{"email": email, "mode": "online", "install": d}, &out)
	return &out, err
}

func (c *client) verifyTrial(ctx context.Context, requestID, code, installID string) (*trialVerifyResponse, error) {
	var out trialVerifyResponse
	err := c.post(ctx, "/v1/trial-requests/"+url.PathEscape(requestID)+"/verify", "", map[string]any{"code": code, "install_id": installID}, &out)
	return &out, err
}
