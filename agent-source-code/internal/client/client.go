// Package client provides HTTP client functionality for communicating with the PatchMon server
package client

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"patchmon-agent/internal/config"
	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/procgroup"
	"patchmon-agent/pkg/models"

	"github.com/go-resty/resty/v2"
	"github.com/sirupsen/logrus"
)

var agentStopping = procgroup.Stopping

// Client handles HTTP communications with the PatchMon server
type Client struct {
	client        *resty.Client
	config        *models.Config
	credentials   *models.Credentials
	logger        *logrus.Logger
	patchStateDir string
}

// truncateResponse truncates a response string to prevent leaking sensitive data in logs
// SECURITY: Error messages should not include full response bodies which may contain
// sensitive information like tokens, internal paths, or system details
func truncateResponse(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "... (truncated)"
}

// IsSkipSSLVerifyEnvSet returns true if PATCHMON_SKIP_SSL_VERIFY is set to "true" or "1"
func IsSkipSSLVerifyEnvSet() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("PATCHMON_SKIP_SSL_VERIFY")))
	return v == "true" || v == "1"
}

// idleConnTimeout drops an idle connection before the server's 60 second IdleTimeout can close it under a request.
const idleConnTimeout = 30 * time.Second

// New creates a new HTTP client
func New(configMgr *config.Manager, logger *logrus.Logger) *Client {
	client := resty.New()
	client.SetTimeout(30 * time.Second)
	client.SetRetryCount(3)
	client.SetRetryWaitTime(2 * time.Second)
	if t, err := client.Transport(); err == nil {
		t.IdleConnTimeout = idleConnTimeout
	}

	client.SetLogger(retryLogger{logger})
	client.OnBeforeRequest(func(_ *resty.Client, r *resty.Request) error {
		if isResultURL(r.URL) {
			return nil
		}
		return licenceHeldError()
	})
	client.OnAfterResponse(func(_ *resty.Client, resp *resty.Response) error {
		if resp.StatusCode() == 200 && isCheckInURL(resp.Request.URL) {
			licenceHold.lifted()
		} else if e := ObserveLicenceRefusal(resp.StatusCode(), resp.Header(), resp.Body()); e != nil {
			logger.WithFields(logrus.Fields{"code": e.Code, "next_attempt_in": LicenceHoldRemaining().Round(time.Minute).String()}).
				Warn("Server refused this host under its licence; holding back requests")
		}
		return nil
	})

	// Configure TLS based on skip_ssl_verify (config or PATCHMON_SKIP_SSL_VERIFY env)
	cfg := configMgr.GetConfig()
	skipVerify := cfg.SkipSSLVerify || IsSkipSSLVerifyEnvSet()
	if skipVerify {
		// Operator-gated insecure TLS for lab/air-gapped deployments.
		logger.Warn("TLS certificate verification disabled - use only with trusted self-signed or internal CA certificates")
		client.SetTLSClientConfig(&tls.Config{
			InsecureSkipVerify: true,
		})
	}

	return &Client{
		client:        client,
		config:        cfg,
		credentials:   configMgr.GetCredentials(),
		logger:        logger,
		patchStateDir: filepath.Join(filepath.Dir(configMgr.GetConfigFile()), "pending-patch-results"),
	}
}

// Ping sends a hash-gated check-in to the server. Pass a non-nil PingRequest
// to ship per-section content hashes and volatile metrics; pass nil to send
// an empty body (legacy heartbeat — useful in pre-collector boot phases).
//
// The server compares the supplied hashes against its stored values and
// replies with a list of stale sections in PingResponse.RequestFull. Caller
// is responsible for kicking a follow-up partial /hosts/update for each.
func (c *Client) Ping(ctx context.Context, req *models.PingRequest) (*models.PingResponse, error) {
	url := fmt.Sprintf("%s/api/%s/hosts/ping", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.WithFields(logrus.Fields{
		"url":    url,
		"method": "POST",
	}).Debug("Sending ping request to server")

	r := c.client.R().
		SetContext(ctx).
		// Without this a nil-body ping goes out over HTTP/2 with no length, and WAF proxies drop it.
		SetContentLength(true).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetResult(&models.PingResponse{})
	if req != nil {
		r = r.SetBody(req)
	}
	resp, err := r.Post(url)

	if err != nil {
		return nil, fmt.Errorf("ping request failed: %w", err)
	}

	if e := licenceRefusalOf(resp); e != nil {
		return nil, e
	}
	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from ping request")
		return nil, fmt.Errorf("ping request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.PingResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// SendUpdate sends package update information to the server
func (c *Client) SendUpdate(ctx context.Context, payload *models.ReportPayload) (*models.UpdateResponse, error) {
	if agentStopping() {
		return nil, procgroup.ErrStopping
	}
	url := fmt.Sprintf("%s/api/%s/hosts/update", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.WithFields(logrus.Fields{
		"url":    url,
		"method": "POST",
	}).Debug("Sending update to server")

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(payload).
		SetResult(&models.UpdateResponse{}).
		Post(url)

	if err != nil {
		return nil, fmt.Errorf("update request failed: %w", err)
	}

	if resp.StatusCode() == 413 {
		return nil, newReportTooLargeError(resp.Body())
	}
	if e := licenceRefusalOf(resp); e != nil {
		return nil, e
	}
	if resp.StatusCode() == http.StatusServiceUnavailable {
		return nil, fmt.Errorf("%w: %s", ErrServerBusy, truncateResponse(resp.String(), 200))
	}
	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from update request")
		return nil, fmt.Errorf("update request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.UpdateResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// GetUpdateInterval gets the current update interval from server
func (c *Client) GetUpdateInterval(ctx context.Context) (*models.UpdateIntervalResponse, error) {
	url := fmt.Sprintf("%s/api/%s/settings/update-interval", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.Debug("Getting update interval from server")

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetResult(&models.UpdateIntervalResponse{}).
		Get(url)

	if err != nil {
		return nil, fmt.Errorf("update interval request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from update interval request")
		return nil, fmt.Errorf("update interval request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.UpdateIntervalResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// SendDockerData sends Docker integration data to the server
func (c *Client) SendDockerData(ctx context.Context, payload *models.DockerPayload) (*models.DockerResponse, error) {
	url := fmt.Sprintf("%s/api/%s/integrations/docker", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.WithFields(logrus.Fields{
		"url":    url,
		"method": "POST",
	}).Debug("Sending Docker data to server")

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(payload).
		SetResult(&models.DockerResponse{}).
		Post(url)

	if err != nil {
		return nil, fmt.Errorf("docker data request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from docker data request")
		return nil, fmt.Errorf("docker data request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.DockerResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// SendDockerImageChecks uploads the latest Docker image update check results.
func (c *Client) SendDockerImageChecks(ctx context.Context, payload *models.DockerImageCheckPayload) (*models.DockerImageCheckResponse, error) {
	url := fmt.Sprintf("%s/api/%s/integrations/docker/image-checks", c.config.PatchmonServer, c.config.APIVersion)

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(payload).
		SetResult(&models.DockerImageCheckResponse{}).
		Post(url)

	if err != nil {
		return nil, fmt.Errorf("docker image check request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from docker image check request")
		return nil, fmt.Errorf("docker image check request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.DockerImageCheckResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// GetIntegrationStatus gets the current integration status from server
func (c *Client) GetIntegrationStatus(ctx context.Context) (*models.IntegrationStatusResponse, error) {
	url := fmt.Sprintf("%s/api/%s/hosts/integrations", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.Debug("Getting integration status from server")

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetResult(&models.IntegrationStatusResponse{}).
		Get(url)

	if err != nil {
		return nil, fmt.Errorf("integration status request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from integration status request")
		return nil, fmt.Errorf("integration status request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.IntegrationStatusResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// SendIntegrationSetupStatus sends the setup status of an integration to the server
func (c *Client) SendIntegrationSetupStatus(ctx context.Context, status *models.IntegrationSetupStatus) error {
	url := fmt.Sprintf("%s/api/%s/hosts/integration-status", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.WithFields(logrus.Fields{
		"integration": status.Integration,
		"enabled":     status.Enabled,
		"status":      status.Status,
	}).Info("Sending integration setup status to server")

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(status).
		Post(url)

	if err != nil {
		return fmt.Errorf("integration setup status request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		return fmt.Errorf("integration setup status request failed with status %d", resp.StatusCode())
	}

	c.logger.Info("Integration setup status sent successfully")
	return nil
}

// SendDockerStatusEvent sends a real-time Docker container status event via WebSocket
func (c *Client) SendDockerStatusEvent(event *models.DockerStatusEvent) error {
	// This will be called by the WebSocket connection in the serve command
	// For now, we'll just log it
	c.logger.WithFields(logrus.Fields{
		"type":         event.Type,
		"container_id": event.ContainerID,
		"name":         event.Name,
		"status":       event.Status,
	}).Debug("Docker status event")
	return nil
}

// SendComplianceData sends compliance scan data to the server
func (c *Client) SendComplianceData(ctx context.Context, payload *models.CompliancePayload) (*models.ComplianceResponse, error) {
	if agentStopping() {
		return nil, procgroup.ErrStopping
	}
	url := fmt.Sprintf("%s/api/%s/compliance/scans", c.config.PatchmonServer, c.config.APIVersion)

	c.logger.WithFields(logrus.Fields{
		"url":    url,
		"method": "POST",
		"scans":  len(payload.Scans),
	}).Debug("Sending compliance data to server")

	resp, err := againWhenBusy(ctx, func() (*resty.Response, error) {
		return c.client.R().
			SetContext(ctx).
			SetHeader("Content-Type", "application/json").
			SetHeader("X-API-ID", c.credentials.APIID).
			SetHeader("X-API-KEY", c.credentials.APIKey).
			SetBody(payload).
			SetResult(&models.ComplianceResponse{}).
			Post(url)
	})

	if err != nil {
		return nil, fmt.Errorf("compliance data request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		c.logger.WithField("response", resp.String()).Debug("Full error response from compliance data request")
		return nil, fmt.Errorf("compliance data request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	result, ok := resp.Result().(*models.ComplianceResponse)
	if !ok {
		return nil, fmt.Errorf("invalid response format")
	}

	return result, nil
}

// SSGVersionResponse represents the server's response to GET /compliance/ssg-version.
type SSGVersionResponse struct {
	Version    string            `json:"version"`
	Files      []string          `json:"files"`
	Signatures map[string]string `json:"signatures,omitempty"`
}

// GetSSGVersion fetches the server's embedded SSG version and available content files.
func (c *Client) GetSSGVersion(ctx context.Context) (*SSGVersionResponse, error) {
	url := fmt.Sprintf("%s/api/%s/compliance/ssg-version", c.config.PatchmonServer, c.config.APIVersion)

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetResult(&SSGVersionResponse{}).
		Get(url)

	if err != nil {
		return nil, fmt.Errorf("ssg-version request failed: %w", err)
	}
	if resp.StatusCode() != 200 {
		return nil, fmt.Errorf("ssg-version request failed with status %d", resp.StatusCode())
	}
	result, ok := resp.Result().(*SSGVersionResponse)
	if !ok {
		return nil, fmt.Errorf("invalid ssg-version response format")
	}
	return result, nil
}

// DownloadSSGContent downloads a specific SSG datastream file from the server.
func (c *Client) DownloadSSGContent(ctx context.Context, filename, destPath string) error {
	url := fmt.Sprintf("%s/api/%s/compliance/ssg-content/%s", c.config.PatchmonServer, c.config.APIVersion, filename)

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetOutput(destPath).
		Get(url)

	if err != nil {
		return fmt.Errorf("ssg-content download failed: %w", err)
	}
	if resp.StatusCode() != 200 {
		return fmt.Errorf("ssg-content download failed with status %d", resp.StatusCode())
	}
	return nil
}

// SendPatchOutput sends patch run output/status to the server (agent-facing patching endpoint)
func (c *Client) SendPatchOutput(ctx context.Context, patchRunID, stage, output, errorMessage string) error {
	if terminalPatchStage(stage) {
		return c.SendPatchFinal(ctx, patchRunID, stage, output, errorMessage, nil)
	}
	url := fmt.Sprintf("%s/api/%s/patching/runs/%s/output", c.config.PatchmonServer, c.config.APIVersion, patchRunID)

	body := map[string]interface{}{
		"stage": stage,
	}
	if output != "" {
		body["output"] = output
	}
	if errorMessage != "" {
		body["error_message"] = errorMessage
	}

	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(body).
		Post(url)

	if err != nil {
		return fmt.Errorf("patch output request failed: %w", err)
	}

	if resp.StatusCode() != 200 {
		return fmt.Errorf("patch output request failed with status %d: %s", resp.StatusCode(), truncateResponse(resp.String(), 200))
	}

	return nil
}

// SendPatchFinal sends a terminal patch stage, with the run's restart state when it is known.
func (c *Client) SendPatchFinal(ctx context.Context, patchRunID, stage, output, errorMessage string, rebootRequired *bool) error {
	body := map[string]interface{}{"stage": stage}
	if output != "" {
		body["output"] = output
	}
	if errorMessage != "" {
		body["error_message"] = errorMessage
	}
	if rebootRequired != nil {
		body["reboot_required"] = *rebootRequired
	}
	if !terminalPatchStage(stage) {
		return fmt.Errorf("invalid final patch stage")
	}
	if items := takePatchItems(patchRunID); len(items) > 0 {
		if kept := itemsForFinal(items); len(kept) > 0 {
			body["items"] = kept
		} else {
			c.logger.WithField("count", len(items)).Warn("Patch run items are too large to send with the final result")
		}
	}
	return c.sendDurablePatchFinal(ctx, patchRunID, body)
}

// SendRebootStatus reports a reboot's progress: rebooting before the restart, or why it was refused or failed.
func (c *Client) SendRebootStatus(ctx context.Context, rebootID, status, errorMessage string, bootTime *time.Time) error {
	body := map[string]interface{}{"status": status}
	if errorMessage != "" {
		body["error"] = errorMessage
	}
	if bootTime != nil {
		body["boot_time"] = bootTime.UTC().Format(time.RFC3339)
	}
	url := fmt.Sprintf("%s/api/%s/hosts/reboots/%s/status", c.config.PatchmonServer, c.config.APIVersion, rebootID)
	return c.postPatchJSON(ctx, url, body, "reboot status")
}

// GuestInventoryError is a non-200 answer to a guest inventory.
type GuestInventoryError struct {
	Status int
	Body   string
	// RetryAfter is how long the server asked this agent to wait; zero when it did not ask.
	RetryAfter time.Duration
}

func (e *GuestInventoryError) Error() string {
	return fmt.Sprintf("guest inventory failed with status %d: %s", e.Status, e.Body)
}

// NotSupported reports whether the server is too old for guest lists: /hosts/guests then matches the
// path of a host and answers 405.
func (e *GuestInventoryError) NotSupported() bool {
	return e.Status == http.StatusNotFound || e.Status == http.StatusMethodNotAllowed
}

// SendGuestInventory posts the hypervisor's guest list to /hosts/guests.
func (c *Client) SendGuestInventory(ctx context.Context, inv *hypervisor.Inventory) error {
	if agentStopping() {
		return procgroup.ErrStopping
	}
	body, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	if len(inv.Guests) > hypervisor.MaxGuests || len(body) > hypervisor.MaxInventoryBytes {
		return fmt.Errorf("the guest list has %d guests in %d bytes; the server takes at most %d guests in %d bytes", len(inv.Guests), len(body), hypervisor.MaxGuests, hypervisor.MaxInventoryBytes)
	}
	return c.postGuests(ctx, body)
}

// SendNotAHypervisor tells the server that this host no longer runs a hypervisor, so it can drop the guests.
func (c *Client) SendNotAHypervisor(ctx context.Context) error {
	if agentStopping() {
		return procgroup.ErrStopping
	}
	return c.postGuests(ctx, []byte(`{"hypervisor":false}`))
}

func (c *Client) postGuests(ctx context.Context, body []byte) error {
	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(body).
		Post(fmt.Sprintf("%s/api/%s/hosts/guests", c.config.PatchmonServer, c.config.APIVersion))
	if err != nil {
		return fmt.Errorf("guest inventory request failed: %w", err)
	}
	if e := licenceRefusalOf(resp); e != nil {
		return e
	}
	if resp.StatusCode() != 200 {
		return &GuestInventoryError{
			Status:     resp.StatusCode(),
			Body:       truncateResponse(resp.String(), 200),
			RetryAfter: retryAfter(resp.StatusCode(), resp.Header()),
		}
	}
	return nil
}

func retryAfter(status int, header http.Header) time.Duration {
	if status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable {
		return 0
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(header.Get("Retry-After")), 10, 64)
	if (err != nil && !errors.Is(err, strconv.ErrRange)) || secs < 0 {
		return 0
	}
	const day = 24 * 60 * 60
	return time.Duration(min(max(secs, 1), day)) * time.Second
}

// GuestJobResult is a node's answer to a guest job.
type GuestJobResult struct {
	Status string          `json:"status"`
	Result json.RawMessage `json:"result"`
	Code   *string         `json:"code"`
	Error  *string         `json:"error"`
	// Secret marks a result that must not be stored on the node.
	Secret bool `json:"-"`
}

// SendGuestJobResult posts a guest job's progress or result.
func (c *Client) SendGuestJobResult(ctx context.Context, jobID string, res *GuestJobResult) error {
	if agentStopping() {
		return procgroup.ErrStopping
	}
	body := *res
	if len(body.Result) == 0 {
		body.Result = json.RawMessage("{}")
	}
	url := fmt.Sprintf("%s/api/%s/hosts/guest-jobs/%s/result", c.config.PatchmonServer, c.config.APIVersion, jobID)
	return c.postPatchJSON(ctx, url, body, "guest job result")
}

// GuestJobRefused reports whether the server's answer to a guest job result is final.
func GuestJobRefused(err error) bool {
	return patchRejected(err)
}

// SendPatchRunItems reports per-update and per-app results for a patch run. The items are kept and sent
// again with the run's final result, so they survive a server that is unreachable now.
func (c *Client) SendPatchRunItems(ctx context.Context, patchRunID string, items []models.PatchRunItem) error {
	rememberPatchItems(patchRunID, items)
	url := fmt.Sprintf("%s/api/%s/patching/runs/%s/items", c.config.PatchmonServer, c.config.APIVersion, patchRunID)
	return c.postPatchJSON(ctx, url, map[string]interface{}{"items": items}, "patch items")
}

func (c *Client) postPatchJSON(ctx context.Context, url string, body interface{}, what string) error {
	resp, err := c.client.R().
		SetContext(ctx).
		SetHeader("Content-Type", "application/json").
		SetHeader("X-API-ID", c.credentials.APIID).
		SetHeader("X-API-KEY", c.credentials.APIKey).
		SetBody(body).
		Post(url)
	if err != nil {
		return fmt.Errorf("%s request failed: %w", what, err)
	}
	if resp.StatusCode() != 200 {
		return &patchStatusError{what: what, status: resp.StatusCode(), body: truncateResponse(resp.String(), 200)}
	}
	return nil
}

// retryLogger is Resty's logger. A first attempt that failed with EOF, the server closing a reused
// connection, is retried at once, so it is logged at debug level instead of as a warning.
type retryLogger struct{ *logrus.Logger }

func (l retryLogger) Warnf(format string, v ...any) {
	if format == "%v, Attempt %v" && len(v) == 2 {
		attempt, _ := v[1].(int)
		err, _ := v[0].(error)
		if attempt == 1 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			l.Debugf(format, v...)
			return
		}
	}
	l.Logger.Warnf(format, v...)
}
