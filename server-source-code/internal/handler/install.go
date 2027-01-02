package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agents"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
)

// InstallHandler handles agent install, bootstrap, ping, update, and agent download endpoints.
type InstallHandler struct {
	hosts      *store.HostsStore
	settings   *store.SettingsStore
	bootstrap  *store.BootstrapStore
	reports    *store.ReportStore
	scriptBase []byte // base script (embedded or from AGENTS_DIR)
	log        *slog.Logger
	lic        *license.Service
	reboots    *HostRebootsHandler
	postPatch  postPatchReportResolver
	audit      *store.AuditLogsStore
	schedQueue PolicySchedulerQueue
	vulnFlips  *VulnScanFlips
	onCheckin  func(ctx context.Context, hostID, apiID string)
	notify     *notifications.Emitter
	db         database.DBProvider
	hvLinks    *store.HypervisorsStore
	hvMatcher  *HypervisorMatcher
	scans      *ScanIntervals
}

// WithScanIntervals has the compliance scan interval sent again after a reinstall, which writes a new config.
func (h *InstallHandler) WithScanIntervals(s *ScanIntervals) *InstallHandler {
	h.scans = s
	return h
}

// WithNotifier lets a refused report raise a host_report_rejected event.
func (h *InstallHandler) WithNotifier(emit *notifications.Emitter, db database.DBProvider) *InstallHandler {
	h.notify = emit
	h.db = db
	return h
}

// WithCheckinHook runs after each authenticated ping and each report; it must not block.
func (h *InstallHandler) WithCheckinHook(fn func(ctx context.Context, hostID, apiID string)) *InstallHandler {
	h.onCheckin = fn
	return h
}

// WithVulnScanFlips starts a CVE scan when a host's policy.yaml stops forbidding it.
func (h *InstallHandler) WithVulnScanFlips(f *VulnScanFlips) *InstallHandler {
	h.vulnFlips = f
	return h
}

// permissionsChanged queues the pending config a changed policy.yaml calls for (off for a new lock), and
// asks the agent to scan when CVE scanning is no longer forbidden.
func (h *InstallHandler) permissionsChanged(r *http.Request, hostID, apiID string, before, after []byte) {
	if after == nil || !policy.LocksDiffer(before, after) {
		return
	}
	turnedOn, err := policy.SyncPermissionChange(r.Context(), hostctx.DBFromContext(r.Context()), hostID, before)
	if err != nil {
		slog.Warn("could not queue the integration changes a policy.yaml change calls for", "host_id", hostID, "error", err)
		return
	}
	if turnedOn && apiID != "" {
		h.vulnFlips.Reconnected(r.Context(), apiID)
	}
}

// PolicySchedulerQueue queues the policy scheduler's per-host check; *asynq.Client satisfies it.
type PolicySchedulerQueue interface {
	Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// WithPolicyScheduler checks a host's on-available trigger after each report it ingests.
func (h *InstallHandler) WithPolicyScheduler(q PolicySchedulerQueue) *InstallHandler {
	h.schedQueue = q
	return h
}

// restateVulnerabilities queues the fix states of a scanned host's CVEs to follow its new package report.
func (h *InstallHandler) restateVulnerabilities(r *http.Request, hostID string) {
	if h.schedQueue == nil || h.db == nil || !queue.HasModuleTask(queue.TypeVulnRestate) {
		return
	}
	scanned, err := h.db.DB(r.Context()).Queries.IsVulnHostScanned(r.Context(), hostID)
	if err == nil && !scanned {
		return
	}
	t, err := queue.NewVulnRestateTask(hostFromRequest(r), hostID)
	if err == nil {
		_, err = h.schedQueue.Enqueue(t)
	}
	if err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		slog.Warn("could not queue the CVE states after a package report", "host_id", hostID, "error", err)
	}
}

const maxReportCollection = time.Hour

func reportAge(receivedAt time.Time, payload *store.ReportPayload) time.Duration {
	return time.Since(receivedAt) + reportCollectionTime(payload)
}

func reportCollectionTime(payload *store.ReportPayload) time.Duration {
	secs := payload.ExecutionTime
	switch {
	case math.IsNaN(secs) || secs < 0 || secs > maxReportCollection.Seconds():
		return maxReportCollection
	case secs > 0:
		return time.Duration(secs * float64(time.Second))
	case payload.AgentExecutionMs == nil:
		return 0
	}
	ms := *payload.AgentExecutionMs
	if ms < 0 || int64(ms) > maxReportCollection.Milliseconds() {
		return maxReportCollection
	}
	return time.Duration(ms) * time.Millisecond
}

type postPatchReportResolver interface {
	ResolvePostPatchReport(ctx context.Context, contextHost string, host *models.Host, needsReboot bool, reportAge time.Duration)
	KeepAwaitingPostPatchReport(ctx context.Context, host *models.Host)
}

// WithPostPatch lets a host's first report after a patch run supply that run's missing restart verdict.
func (h *InstallHandler) WithPostPatch(p postPatchReportResolver) *InstallHandler {
	h.postPatch = p
	return h
}

// WithAudit records hosts withdrawing policy.yaml permissions in the audit log.
func (h *InstallHandler) WithAudit(a *store.AuditLogsStore) *InstallHandler {
	h.audit = a
	return h
}

// WithReboots completes pending reboots when a check-in reports a new boot time.
func (h *InstallHandler) WithReboots(r *HostRebootsHandler) *InstallHandler {
	h.reboots = r
	return h
}

func reportedPlatform(h *models.Host) string {
	if store.IsMacOSHost(h.PackageManager, h.OSType) {
		return "darwin"
	}
	return util.InferHostOS(nil, h.OSType)
}

// WithLicense enables seat tracking and licence limits on agent reports.
func (h *InstallHandler) WithLicense(lic *license.Service) *InstallHandler {
	h.lic = lic
	return h
}

func (h *InstallHandler) admitReport(ctx context.Context, host *models.Host, payload *store.ReportPayload) error {
	if h.lic == nil {
		return nil
	}
	after := *host
	if payload.OSType != "" {
		after.OSType = payload.OSType
	}
	if payload.PackageManager != "" {
		pm := payload.PackageManager
		after.PackageManager = &pm
	}
	if payload.MachineID != "" {
		mid := payload.MachineID
		after.MachineID = &mid
	}
	if err := h.lic.AdmitHostChange(ctx, host, &after); err != nil {
		if _, refused := license.AsRefusal(err); refused {
			h.noteLicenseRefused(ctx, host, reportedPlatform(&after))
		}
		return err
	}
	if host.LicenseRefusedPlatform != nil {
		if err := h.hosts.SetLicenseRefused(ctx, host.ID, ""); err != nil {
			slog.Warn("update: could not clear licence refusal", "host_id", host.ID, "error", err)
		}
	}
	h.lic.TouchSeat(ctx, &after)
	return nil
}

func (h *InstallHandler) noteLicenseRefused(ctx context.Context, host *models.Host, platform string) {
	if host.ReadOnlyAt != nil || (host.LicenseRefusedPlatform != nil && *host.LicenseRefusedPlatform == platform) {
		return
	}
	if err := h.hosts.SetLicenseRefused(ctx, host.ID, platform); err != nil {
		slog.Warn("could not mark host refused by licence", "host_id", host.ID, "error", err)
	}
}

// NewInstallHandler creates a new install handler.
func NewInstallHandler(hosts *store.HostsStore, settings *store.SettingsStore, bootstrap *store.BootstrapStore, reports *store.ReportStore, log *slog.Logger) *InstallHandler {
	if log == nil {
		log = slog.Default()
	}
	return &InstallHandler{
		hosts:      hosts,
		settings:   settings,
		bootstrap:  bootstrap,
		reports:    reports,
		scriptBase: loadScript(),
		log:        log,
	}
}

func loadScript() []byte {
	if dir := os.Getenv("AGENTS_DIR"); dir != "" {
		b, err := os.ReadFile(dir + "/patchmon_install.sh")
		if err == nil {
			return normalizeLineEndings(b)
		}
	}
	return normalizeLineEndings(agents.PatchmonInstallScript)
}

func loadRemoveScript() []byte {
	if dir := os.Getenv("AGENTS_DIR"); dir != "" {
		b, err := os.ReadFile(dir + "/patchmon_remove.sh")
		if err == nil {
			return normalizeLineEndings(b)
		}
	}
	return normalizeLineEndings(agents.PatchmonRemoveScript)
}

func loadWindowsInstallScript() []byte {
	if dir := os.Getenv("AGENTS_DIR"); dir != "" {
		b, err := os.ReadFile(dir + "/patchmon_install_windows.ps1")
		if err == nil {
			return normalizeLineEndings(b)
		}
	}
	return normalizeLineEndings(agents.PatchmonWindowsInstallScript)
}

func loadWindowsRemoveScript() []byte {
	if dir := os.Getenv("AGENTS_DIR"); dir != "" {
		b, err := os.ReadFile(dir + "/patchmon_remove_windows.ps1")
		if err == nil {
			return normalizeLineEndings(b)
		}
	}
	return normalizeLineEndings(agents.PatchmonWindowsRemoveScript)
}

func normalizeLineEndings(b []byte) []byte {
	s := string(b)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return []byte(s)
}

func inferHostOS(expectedPlatform *string, osType string) string {
	return util.InferHostOS(expectedPlatform, osType)
}

const unixInstallHeader = `#!/bin/sh
export PATCHMON_URL="%s"
export PATCHMON_OS="%s"
export BOOTSTRAP_TOKEN="%s"
export CURL_FLAGS="%s"
export SKIP_SSL_VERIFY="%s"
export FORCE_INSTALL="%s"
export PATCHMON_HOST_ID="%s"
%s
# Fetch actual credentials using bootstrap token (one-time use, expires in 5 minutes)
fetch_credentials() {
    CREDS=$(printf '{"token": "%%s"}' "${BOOTSTRAP_TOKEN}" | curl ${CURL_FLAGS} -X POST "${PATCHMON_URL}/api/v1/hosts/bootstrap/exchange" \
        -H "Content-Type: application/json" \
        -d @- 2>/dev/null)

    if [ -z "$CREDS" ] || echo "$CREDS" | grep -q '"error"'; then
        CORS_CODE=$(echo "$CREDS" | grep -oE '"code":"(cors|host)_mismatch"' | cut -d'"' -f4)
        if [ -n "$CORS_CODE" ]; then
            echo "ERROR: The PatchMon server rejected the URL this host used (${CORS_CODE}). The hostname in Settings > Server URL must be listed in CORS_ORIGIN."
            echo "Server response: $CREDS"
        else
            echo "ERROR: Failed to fetch credentials. Bootstrap token may have expired."
            [ -n "$CREDS" ] && echo "Server response: $CREDS"
            echo "Please request a new installation script."
        fi
        exit 1
    fi

    export API_ID=$(echo "$CREDS" | grep -o '"apiId":"[^"]*"' | cut -d'"' -f4)
    export API_KEY=$(echo "$CREDS" | grep -o '"apiKey":"[^"]*"' | cut -d'"' -f4)

    if [ -z "$API_ID" ] || [ -z "$API_KEY" ]; then
        echo "ERROR: Invalid credentials received from server."
        exit 1
    fi
}
fetch_credentials
`

// ServeInstall handles GET /api/v1/hosts/install.
// Requires X-API-ID and X-API-KEY headers. Serves the install script with env vars and bootstrap token injected.
func (h *InstallHandler) ServeInstall(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if err := recover(); err != nil {
			slog.Error("install handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}

	if len(h.scriptBase) == 0 {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Installation script not found"})
		return
	}

	h.scans.Reinstalled(r.Context(), host.ID)

	settings, _ := h.settings.GetFirst(r.Context())
	storedURL := ""
	curlFlags := "-s"
	skipSSLVerify := "false"
	if settings != nil {
		storedURL = settings.ServerURL
		if settings.IgnoreSSLSelfSigned {
			curlFlags = "-sk"
			skipSSLVerify = "true"
		}
	}
	serverURL := EffectiveServerURL(r, storedURL)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "X-Forwarded-Host, X-Forwarded-Proto")

	forceInstall := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	architecture := r.URL.Query().Get("arch")
	// Allowlist architecture to prevent shell injection in generated install script.
	validArchitectures := map[string]bool{"amd64": true, "386": true, "arm64": true, "arm": true}
	if architecture != "" && !validArchitectures[architecture] {
		architecture = ""
	}
	osParam := r.URL.Query().Get("os")
	if osParam != "linux" && osParam != "freebsd" && osParam != "windows" && osParam != "darwin" {
		osParam = inferHostOS(host.ExpectedPlatform, host.OSType)
	}
	if osParam == "darwin" && !macOSAgentsEnabled(r.Context()) {
		writeMacOSAgentsDisabled(r.Context(), w)
		return
	}
	hostIDValue := ""
	if util.ValidHostID(host.ID) {
		hostIDValue = host.ID
	}

	// Windows: serve PowerShell script with env vars
	if osParam == "windows" {
		// PowerShell writes the text of this script to a log that every user of the machine can read, so a caller that
		// hands the script its credentials in the environment gets no token in it.
		token := ""
		if r.Header.Get("X-PatchMon-Credentials") != "env" {
			if h.bootstrap == nil {
				JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Bootstrap service unavailable"})
				return
			}
			var err error
			if token, err = h.bootstrap.GenerateToken(r.Context(), host.ApiID, apiKey); err != nil {
				JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to generate bootstrap token"})
				return
			}
		}
		script := loadWindowsInstallScript()
		if len(script) == 0 {
			JSON(w, http.StatusNotFound, map[string]string{"error": "Windows installation script not found"})
			return
		}
		envBlock := fmt.Sprintf("$env:PATCHMON_SERVER_URL = \"%s\"\n$env:PATCHMON_BOOTSTRAP_TOKEN = \"%s\"\n$env:PATCHMON_IGNORE_SSL = \"%s\"\n$env:PATCHMON_HOST_ID = \"%s\"\n\n", serverURL, token, skipSSLVerify, hostIDValue)
		// Remove shebang if present (PowerShell scripts may have # optional)
		if bytes.HasPrefix(script, []byte("#!")) {
			script = append([]byte("#"), script[1:]...)
		}
		script = append([]byte(envBlock), script...)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `inline; filename="patchmon_install_windows.ps1"`)
		_, _ = w.Write(script)
		return
	}

	if h.bootstrap == nil {
		JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Bootstrap service unavailable"})
		return
	}
	token, err := h.bootstrap.GenerateToken(r.Context(), host.ApiID, apiKey)
	if err != nil {
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to generate bootstrap token"})
		return
	}

	archExport := ""
	if architecture != "" {
		archExport = fmt.Sprintf("export ARCHITECTURE=\"%s\"\n", architecture)
	}
	if osParam == "darwin" {
		enrollToken, err := h.bootstrap.GenerateToken(r.Context(), host.ApiID, apiKey)
		if err != nil {
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to generate bootstrap token"})
			return
		}
		archExport += fmt.Sprintf("export ENROLL_TOKEN=\"%s\"\n", enrollToken)
		if macToolsRequested(r) {
			archExport += "export PATCHMON_MAC_TOOLS=\"1\"\n"
		}
	}
	forceStr := "false"
	if forceInstall {
		forceStr = "true"
	}

	envBlock := fmt.Sprintf(unixInstallHeader, serverURL, osParam, token, curlFlags, skipSSLVerify, forceStr, hostIDValue, archExport)

	// Remove shebang from original script and prepend env block
	script := h.scriptBase
	if bytes.HasPrefix(script, []byte("#!")) {
		script = append([]byte("#"), script[1:]...)
	}
	script = append([]byte(envBlock), script...)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="patchmon_install.sh"`)
	_, _ = w.Write(script)
}

// ServeRemove handles GET /api/v1/hosts/remove.
// Public endpoint (no auth). Serves the agent removal script with CURL_FLAGS from settings.
func (h *InstallHandler) ServeRemove(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if err := recover(); err != nil {
			slog.Error("remove handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()
	osParam := r.URL.Query().Get("os")
	if osParam == "windows" {
		script := loadWindowsRemoveScript()
		if len(script) == 0 {
			JSON(w, http.StatusNotFound, map[string]string{"error": "Windows removal script not found"})
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `inline; filename="patchmon_remove_windows.ps1"`)
		_, _ = w.Write(script)
		return
	}
	script := loadRemoveScript()
	if len(script) == 0 {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Removal script not found"})
		return
	}
	curlFlags := "-s"
	if settings, _ := h.settings.GetFirst(r.Context()); settings != nil && settings.IgnoreSSLSelfSigned {
		curlFlags = "-sk"
	}
	envPrefix := []byte("#!/bin/sh\nexport CURL_FLAGS=\"" + curlFlags + "\"\n\n")
	// Replace shebang in script with comment so we can prepend our own
	if bytes.HasPrefix(script, []byte("#!")) {
		script = append([]byte("#"), script[1:]...)
	}
	script = append(envPrefix, script...)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="patchmon_remove.sh"`)
	_, _ = w.Write(script)
}

// BootstrapExchange handles POST /api/v1/hosts/bootstrap/exchange.
// Consumes a one-time bootstrap token and returns apiId and apiKey.
func (h *InstallHandler) BootstrapExchange(w http.ResponseWriter, r *http.Request) {
	if h.bootstrap == nil {
		JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Bootstrap service unavailable"})
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Token == "" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Bootstrap token required"})
		return
	}

	apiID, apiKey, ok := h.bootstrap.ConsumeToken(r.Context(), req.Token)
	if !ok {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid or expired bootstrap token"})
		return
	}

	JSON(w, http.StatusOK, map[string]string{
		"apiId":  apiID,
		"apiKey": apiKey,
	})
}

// ServePing handles POST /api/v1/hosts/ping.
//
// Hash-gated agent check-in. The agent ships its per-section content hashes
// (and volatile metrics like CPU/RAM/uptime) on every cycle; the server
// compares against stored hashes and replies with the list of stale sections
// in `requestFull`. The agent then fires a follow-up POST /hosts/update for
// just those sections.
//
// Empty body is supported as a legacy heartbeat path so old agents keep
// working unmodified — they get the same response shape they always did
// (without `requestFull`), and their next /hosts/update is treated as a
// full report.
func (h *InstallHandler) ServePing(w http.ResponseWriter, r *http.Request) {
	pingStart := time.Now()
	defer func() {
		if err := recover(); err != nil {
			slog.Error("ping handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()

	if r.Method != http.MethodPost {
		JSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}

	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	checkin, err := h.hosts.GetCheckin(r.Context(), apiID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "ping: host check-in", err, logref.AgentKey, logref.Agent(apiID))
		return
	}
	if err != nil || checkin == nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	ok, err := util.VerifyAPIKey(apiKey, checkin.ApiKey)
	if err != nil || !ok {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}
	if h.lic != nil && checkin.Seat.ReadOnlyAt != nil {
		refuseAgent(r.Context(), w, apiID, apiKey, license.ReadOnlyRefusal())
		return
	}

	// Decode body. Empty body (legacy heartbeat, including chunked-encoded
	// empty bodies that arrive with ContentLength=-1) is supported.
	// io.EOF on the first read means there were no bytes to decode — fall
	// through to the legacy heartbeat path. Unknown fields are tolerated
	// so newer agents shipping additional optional fields keep working
	// against older servers (forward compat).
	var req models.PingRequest
	hasBody := false
	if r.ContentLength != 0 {
		done, err := decodeAgentBody(r, pingShape, &req)
		defer done()
		switch {
		case err == nil:
			hasBody = true
		case errors.Is(err, io.EOF):
			// Empty body on a chunked or unspecified-length request.
			// Treat as legacy heartbeat.
			hasBody = false
		default:
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				slog.Warn("ping: body exceeded AGENT_PING_BODY_LIMIT", "host_id", checkin.ID, "limit_bytes", tooLarge.Limit)
				h.rejectUpdate(w, r, checkin.ID, "ping", nil, http.StatusRequestEntityTooLarge,
					fmt.Sprintf("Check-in exceeds the %s AGENT_PING_BODY_LIMIT. Raise it in Settings then Environment. A host with many mounted volumes can need this.", formatBytesEnv(tooLarge.Limit)),
					pingStart)
				return
			}
			if status, message := agentBodyRefusal(w, err); status != http.StatusBadRequest {
				slog.Warn("ping: refused", "host_id", checkin.ID, "error", err)
				h.rejectUpdate(w, r, checkin.ID, "ping", nil, status, message, pingStart)
				return
			}
			JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
			return
		}
	}

	// Volatile metrics ride on every ping body. Apply them via a dedicated
	// COALESCE-guarded UPDATE so omitted fields don't clobber. Also bumps
	// last_update + status so the legacy heartbeat side-effect is preserved.
	if h.lic != nil {
		if err := h.lic.AdmitHostChange(r.Context(), &checkin.Seat, &checkin.Seat); err != nil {
			if ref, ok := license.AsRefusal(err); ok {
				h.noteLicenseRefused(r.Context(), &checkin.Seat, reportedPlatform(&checkin.Seat))
				refuseAgent(r.Context(), w, apiID, apiKey, ref)
				return
			}
			slog.Error("ping: licence check failed", "host_id", checkin.ID, "error", err)
			JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Licence check failed"})
			return
		}
		if rp := checkin.Seat.LicenseRefusedPlatform; rp != nil && *rp == reportedPlatform(&checkin.Seat) {
			if err := h.hosts.SetLicenseRefused(r.Context(), checkin.ID, ""); err != nil {
				slog.Warn("ping: could not clear licence refusal", "host_id", checkin.ID, "error", err)
			}
		}
	}
	if hasBody {
		h.dropNodePermissions(r.Context(), checkin.ID, req.HostPermissions)
		mp := buildMetricsParams(&req)
		if err := h.hosts.UpdateMetrics(r.Context(), checkin.ID, mp); err != nil {
			slog.Error("failed to update host metrics", "host_id", checkin.ID, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Ping failed"})
			return
		}
		h.noteWithdrawnPermissions(r, checkin.ID, checkin.FriendlyName, checkin.AgentPermissions, mp.AgentPermissions)
		h.permissionsChanged(r, checkin.ID, r.Header.Get("X-API-ID"), checkin.AgentPermissions, mp.AgentPermissions)
		if err := h.hosts.SetInstallWarning(r.Context(), checkin.ID, req.Metrics.InstallWarning); err != nil {
			slog.Error("failed to update host install warning", "host_id", checkin.ID, "error", err)
		}
		if req.Metrics.BootTime != nil {
			seat := checkin.Seat
			seat.ID, seat.FriendlyName, seat.Hostname = checkin.ID, checkin.FriendlyName, checkin.Hostname
			h.reboots.ObserveBoot(r.Context(), &seat, req.Metrics.BootTime)
		}
	} else {
		// Legacy heartbeat: just bump last_update.
		if err := h.hosts.UpdatePing(r.Context(), checkin.ID); err != nil {
			slog.Error("failed to update host ping", "host_id", checkin.ID, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Ping failed"})
			return
		}
	}

	if h.onCheckin != nil {
		h.onCheckin(r.Context(), checkin.ID, apiID)
	}

	// Hash compare. If the agent shipped no body (legacy) we skip this and
	// `requestFull` stays empty — matches previous behaviour exactly.
	var requestFull []string
	hostIDMismatch := false
	if hasBody {
		requestFull = computeRequestFull(checkin, &req.Hashes)
		hostIDMismatch = h.observeAgentIdentity(r.Context(), checkin.ID, checkin.ReportedHostID,
			claimedHostID(req.HostID), checkin.Identity, req.MachineID, req.Hashes.HostnameHash)
	}

	now := time.Now()
	friendlyName := checkin.FriendlyName
	if friendlyName == "" && checkin.Hostname != nil {
		friendlyName = *checkin.Hostname
	}
	if friendlyName == "" {
		friendlyName = apiID
	}

	resp := map[string]interface{}{
		"message":      "Ping successful",
		"timestamp":    now.Format(time.RFC3339),
		"friendlyName": friendlyName,
		"agentStartup": true,
		// Capability marker for the hash gate. A pre-2.0.3 server returns 200
		// with no `requestFull` and no `hashGate`, which a hash-gated agent
		// would otherwise read as "steady state, nothing to send" forever: the
		// host keeps bumping last_update and looks perfectly healthy while
		// every section silently goes stale. The agent treats the ABSENCE of
		// this key as "server does not support the hash gate" and falls back to
		// sending full reports. The key name and value are a fixed contract
		// with the agent — do not rename or change the shape.
		"hashGate": true,
		// The agent hashes and sends a package field only when the server lists it here.
		"capabilities": agentCapabilities,
		"integrations": map[string]bool{
			"docker":     checkin.DockerEnabled,
			"compliance": checkin.ComplianceEnabled,
		},
		"hostId": checkin.ID,
	}
	if len(requestFull) > 0 {
		resp["requestFull"] = requestFull
	}
	if hostIDMismatch {
		resp["hostIdMismatch"] = true
	}

	// Record one update_history row per ping cycle for the Agent Activity
	// feed. Best-effort: failure is logged but does not fail the ping — the
	// agent has already done its work and the activity row is a UI nicety.
	// sections_unchanged = enabled hash-gated sections \ requestFull (server
	// is happy with whatever the agent has stored for those). Metrics ride on
	// every ping body, so they are the only "updated" section for a normal
	// body ping; legacy empty-body pings emit no updated sections.
	stale := make(map[string]struct{}, len(requestFull))
	for _, s := range requestFull {
		stale[s] = struct{}{}
	}
	pingSections := []string{
		models.SectionPackages,
		models.SectionRepos,
		models.SectionInterfaces,
		models.SectionHostname,
	}
	if checkin.DockerEnabled {
		pingSections = append(pingSections, models.SectionDocker)
	}
	if checkin.ComplianceEnabled {
		pingSections = append(pingSections, models.SectionCompliance)
	}
	unchanged := []string{}
	if hasBody {
		unchanged = make([]string, 0, len(pingSections))
		for _, s := range pingSections {
			if _, ok := stale[s]; !ok {
				unchanged = append(unchanged, s)
			}
		}
	}
	sectionsSent := []string{}
	if hasBody {
		sectionsSent = append(sectionsSent, models.SectionMetrics)
	}
	procSec := time.Since(pingStart).Seconds()
	var payloadKb *float64
	if r.ContentLength > 0 {
		v := float64(r.ContentLength) / 1024.0
		payloadKb = &v
	}
	var agentExec *int
	if hasBody && req.AgentExecutionMs != nil {
		agentExec = req.AgentExecutionMs
	}
	if err := h.reports.InsertActivityRow(r.Context(), store.AgentActivityInsert{
		HostID:            checkin.ID,
		ReportType:        "ping",
		SectionsSent:      sectionsSent,
		SectionsUnchanged: unchanged,
		PayloadSizeKb:     payloadKb,
		ServerProcessing:  &procSec,
		AgentExecutionMs:  agentExec,
		Status:            "success",
		ErrorMessage:      nil,
	}); err != nil {
		slog.Warn("ping: failed to record agent activity row", "host_id", checkin.ID, "error", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// buildMetricsParams maps a PingRequest's metrics into the store's update
// param shape. Empty / zero-valued fields stay nil so COALESCE preserves the
// existing column value.
func buildMetricsParams(req *models.PingRequest) store.HostMetricsParams {
	mp := store.HostMetricsParams{}
	m := &req.Metrics
	if m.CPUCores != nil {
		c := int32(*m.CPUCores)
		mp.CPUCores = &c
	}
	if m.CPUModel != nil && *m.CPUModel != "" {
		mp.CPUModel = m.CPUModel
	}
	if m.RAMInstalled != nil {
		mp.RAMInstalled = m.RAMInstalled
	}
	if m.SwapSize != nil {
		mp.SwapSize = m.SwapSize
	}
	if m.SystemUptime != nil && *m.SystemUptime != "" {
		mp.SystemUptime = m.SystemUptime
	}
	if m.BootTime != nil {
		mp.BootTime = m.BootTime
	}
	if m.NeedsReboot != nil {
		mp.NeedsReboot = m.NeedsReboot
	}
	if m.RebootReason != nil {
		mp.RebootReason = m.RebootReason
	}
	if len(m.DiskDetails) > 0 {
		if b, err := json.Marshal(m.DiskDetails); err == nil {
			mp.DiskDetails = b
		}
	}
	if len(m.LoadAverage) > 0 {
		if b, err := json.Marshal(m.LoadAverage); err == nil {
			mp.LoadAverage = b
		}
	}
	if req.AgentVersion != "" {
		v := req.AgentVersion
		mp.AgentVersion = &v
	}
	if util.ValidConfigVersion(req.ConfigVersion) {
		v := req.ConfigVersion
		mp.ConfigVersion = &v
	}
	if id := claimedHostID(req.HostID); id != "" {
		mp.ReportedHostID = &id
	}
	mp.AgentPermissions = req.HostPermissions.Normalised()
	return mp
}

// computeRequestFull diffs the agent's claimed hashes against the stored
// hashes and returns the section identifiers the server needs filled in.
// A NULL stored hash, an empty agent hash, or a mismatch all flag the
// section as stale. Docker / compliance entries are suppressed when the
// integration is disabled server-side — the agent should not bother
// shipping data the operator has switched off.
func computeRequestFull(c *store.HostCheckin, h *models.PingHashes) []string {
	out := make([]string, 0, len(models.AllSections))
	stale := func(stored *string, agent string) bool {
		if stored == nil || *stored == "" {
			return true
		}
		if agent == "" {
			return true
		}
		return *stored != agent
	}
	if stale(c.Hashes.PackagesHash, h.PackagesHash) {
		out = append(out, models.SectionPackages)
	}
	if stale(c.Hashes.ReposHash, h.ReposHash) {
		out = append(out, models.SectionRepos)
	}
	if stale(c.Hashes.InterfacesHash, h.InterfacesHash) {
		out = append(out, models.SectionInterfaces)
	}
	if stale(c.Hashes.HostnameHash, h.HostnameHash) {
		out = append(out, models.SectionHostname)
	}
	if c.DockerEnabled && stale(c.Hashes.DockerHash, h.DockerHash) {
		out = append(out, models.SectionDocker)
	}
	if c.ComplianceEnabled && stale(c.Hashes.ComplianceHash, h.ComplianceHash) {
		out = append(out, models.SectionCompliance)
	}
	return out
}

// ServeUpdateInterval handles GET /api/v1/settings/update-interval.
// Agent fetches current update interval on startup (API key auth).
func (h *InstallHandler) ServeUpdateInterval(w http.ResponseWriter, r *http.Request) {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}

	settings, err := h.settings.GetFirst(r.Context())
	interval := 60
	if err == nil && settings != nil && settings.UpdateInterval > 0 {
		interval = settings.UpdateInterval
	}

	resp := map[string]interface{}{
		"updateInterval": interval,
	}
	if err == nil && settings != nil {
		resp["aptDisableRetries"] = settings.AptDisableRetries
	}

	JSON(w, http.StatusOK, resp)
}

// rejectUpdate writes an error response for a rejected /hosts/update or ping AND
// records a matching "error" row in the Agent Activity feed.
//
// Without the activity row a rejection is completely invisible in the UI: the
// agent keeps pinging successfully every cycle, so the feed shows an unbroken
// healthy stream while no content has landed for hours. Every hash-mismatch and
// coherence rejection below is a symptom of a real client/server disagreement
// that an operator needs to be able to see.
//
// Recording the row is best-effort — the response is what matters.
func (h *InstallHandler) rejectUpdate(w http.ResponseWriter, r *http.Request, hostID, reportType string, sectionsSent []string, status int, reason string, start time.Time) {
	recordRejectedActivity(h.reports, r, hostID, reportType, sectionsSent, reason, start)
	JSON(w, status, map[string]string{"error": reason})
}

const maxReportPackages = 10000

// rejectOversizedReport answers 413 with a machine-readable code and flags the
// host, so a host whose inventory cannot land does not look current.
func (h *InstallHandler) rejectOversizedReport(w http.ResponseWriter, r *http.Request, host *models.Host, reportType string, sectionsSent []string, code, message string, start time.Time, extra map[string]any) {
	ctx := context.WithoutCancel(r.Context())
	entered, err := h.hosts.MarkReportRejected(ctx, host.ID, code, message, time.Now())
	if err != nil {
		slog.Warn("update: failed to flag the host's rejected report", "host_id", host.ID, "error", err)
	} else if entered {
		h.emitReportRejected(ctx, r, host, code, message)
	}
	recordRejectedActivity(h.reports, r.WithContext(ctx), host.ID, reportType, sectionsSent, message, start)
	body := map[string]any{"error": message, "code": code}
	for k, v := range extra {
		body[k] = v
	}
	JSON(w, http.StatusRequestEntityTooLarge, body)
}

func (h *InstallHandler) emitReportRejected(ctx context.Context, r *http.Request, host *models.Host, code, message string) {
	if h.notify == nil || h.db == nil {
		return
	}
	d := h.db.DB(ctx)
	if d == nil {
		return
	}
	name := host.FriendlyName
	if name == "" && host.Hostname != nil {
		name = *host.Hostname
	}
	h.notify.EmitEvent(ctx, d, hostctx.TenantHostKey(r.Context()), notifications.Event{
		Type:          "host_report_rejected",
		Severity:      alerts.ResolveSeverity(ctx, d, "host_report_rejected", "warning"),
		Title:         fmt.Sprintf("Host Report Rejected - %s", name),
		Message:       fmt.Sprintf("The server refused the package report from host \"%s\", so its package data is out of date. %s", name, message),
		ReferenceType: "host",
		ReferenceID:   host.ID,
		Metadata: map[string]interface{}{
			"host_id":   host.ID,
			"host_name": name,
			"reason":    code,
		},
	})
}

// ServeUpdate handles POST /api/v1/hosts/update.
// Agent sends package and system info report.
func (h *InstallHandler) ServeUpdate(w http.ResponseWriter, r *http.Request) {
	updateStart := time.Now()
	defer func() {
		if err := recover(); err != nil {
			slog.Error("update handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()

	if r.Method != http.MethodPost {
		JSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method not allowed"})
		return
	}

	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}

	var payload store.ReportPayload
	body := &countedBody{ReadCloser: r.Body}
	r.Body = body
	done, err := decodeAgentBody(r, reportShape, &payload)
	defer done()
	payload.SizeBytes = body.n
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			slog.Warn("update: body exceeded AGENT_UPDATE_BODY_LIMIT", "host_id", host.ID, "limit_bytes", tooLarge.Limit)
			h.rejectOversizedReport(w, r, host, "full", nil, store.ReportRejectedBodyTooLarge,
				fmt.Sprintf("Report exceeds the %s AGENT_UPDATE_BODY_LIMIT. Raise it in Settings then Environment, and raise the body size limit on any reverse proxy in front of PatchMon.", formatBytesEnv(tooLarge.Limit)),
				updateStart, map[string]any{"limit_bytes": tooLarge.Limit})
			return
		}
		var tooMany *jsonlimit.LimitError
		if errors.As(err, &tooMany) {
			slog.Warn("update: too many entries", "host_id", host.ID, "list", tooMany.List, "limit", tooMany.Max)
			code, message := store.ReportRejectedTooManyEntries, fmt.Sprintf("Report holds more than %d entries in %s, the most one report can hold.", tooMany.Max, tooMany.List)
			extra := map[string]any{"list": tooMany.List, "max_entries": tooMany.Max}
			if tooMany.List == "packages" {
				code, message = store.ReportRejectedTooManyPackages, fmt.Sprintf("Report lists more than %d packages; one report can hold %d.", tooMany.Max, maxReportPackages)
				extra = map[string]any{"max_packages": maxReportPackages}
			}
			h.rejectOversizedReport(w, r, host, "full", nil, code, message, updateStart, extra)
			return
		}
		var longText *jsonlimit.TextError
		if errors.As(err, &longText) {
			slog.Warn("update: text too long", "host_id", host.ID, "text", longText.Text, "limit_bytes", longText.Max)
			_, message := agentBodyRefusal(w, err)
			h.rejectOversizedReport(w, r, host, "full", nil, store.ReportRejectedTextTooLong, message, updateStart,
				map[string]any{"text": longText.Text, "limit_bytes": longText.Max})
			return
		}
		if errors.Is(err, errServerBusy) {
			status, message := agentBodyRefusal(w, err)
			slog.Warn("update: no memory for the report in time", "host_id", host.ID)
			h.rejectUpdate(w, r, host.ID, "full", nil, status, message, updateStart)
			return
		}
		h.rejectUpdate(w, r, host.ID, "full", nil, http.StatusBadRequest, "Invalid request body", updateStart)
		return
	}

	// Resolve which sections this payload claims to deliver. An absent
	// `sections` field means full report (legacy/old-agent path) — every
	// claimed top-level block is processed.
	reportType := "full"
	if len(payload.Sections) > 0 {
		reportType = "partial"
	}
	reject := func(status int, reason string) {
		h.rejectUpdate(w, r, host.ID, reportType, payload.Sections, status, reason, updateStart)
	}

	var sections store.ReportSections
	if len(payload.Sections) > 0 {
		sections = store.SectionsFromList(payload.Sections)
		// Validate: at least one known section must be claimed. An empty
		// list after parsing means agent sent only unknown section names.
		if !sections.Packages && !sections.Repos && !sections.Interfaces && !sections.Hostname {
			reject(http.StatusBadRequest, "sections must contain at least one of packages, repos, interfaces, hostname")
			return
		}
		// Section/payload coherence — an unclaimed section MUST be empty so we
		// don't accidentally write a section the agent didn't intend to send.
		//
		// The inverse (claimed but empty) is NOT symmetrical:
		//
		//   * packages: an empty package list is never a legitimate state. Every
		//     supported platform has installed packages, and accepting an empty
		//     list would DELETE the host's entire package inventory (the
		//     packages section is delete-then-reinsert). An empty array here
		//     always means a broken collector, so it stays a 400.
		//   * repos: an empty repository list IS legitimate — an unsupported
		//     package manager, a dnf parse soft-fail, or simply a host with no
		//     configured repositories all produce one. Rejecting it used to
		//     kill the ENTIRE bundled update (packages, interfaces and hostname
		//     went down with it) and, because repos_hash then stayed NULL, the
		//     next ping asked for repos again — so such a host never delivered
		//     any section again. It is accepted and converges on the empty set.
		if sections.Packages && len(payload.Packages) == 0 {
			reject(http.StatusBadRequest, "sections claims 'packages' but packages array is empty")
			return
		}
		if !sections.Packages && len(payload.Packages) > 0 {
			reject(http.StatusBadRequest, "packages provided but 'packages' not in sections")
			return
		}
		if !sections.Repos && len(payload.Repositories) > 0 {
			reject(http.StatusBadRequest, "repositories provided but 'repos' not in sections")
			return
		}
		// Hostname coherence: the content write below is guarded on a non-empty
		// hostname but the hash write is not, so a claimed-but-empty hostname
		// would store the hash of "" while the column kept its old value —
		// permanently "in sync" according to the hash gate and permanently
		// stale in reality.
		//
		// Drop the offending section instead of rejecting the request. A 400
		// here would kill the ENTIRE bundle: packages, repos and interfaces
		// would all die alongside the one bad section, which is exactly the
		// failure shape documented for repos above. With the section dropped,
		// hostname_hash is left unwritten so the next ping simply asks for
		// hostname again, while every other section in this report still lands.
		if sections.Hostname && payload.Hostname == "" {
			slog.Warn("update: sections claims 'hostname' but hostname is empty; dropping that section and processing the remainder",
				"host_id", host.ID)
			sections.Hostname = false
		}
	} else {
		sections = store.FullReport()
		if len(payload.Packages) == 0 {
			reject(http.StatusBadRequest, "Packages array is required")
			return
		}
	}

	if err := h.admitReport(r.Context(), host, &payload); err != nil {
		if ref, ok := license.AsRefusal(err); ok {
			refuseAgent(r.Context(), w, apiID, apiKey, ref)
			return
		}
		slog.Error("update: licence check failed", "host_id", host.ID, "error", err)
		reject(http.StatusServiceUnavailable, "Licence check failed")
		return
	}

	if len(payload.Packages) > maxReportPackages {
		h.rejectOversizedReport(w, r, host, reportType, payload.Sections, store.ReportRejectedTooManyPackages,
			fmt.Sprintf("Report lists %d packages, more than the %d one report can hold.", len(payload.Packages), maxReportPackages),
			updateStart, map[string]any{"max_packages": maxReportPackages})
		return
	}

	// Drift check: if the agent supplied a hash for a section, recompute the
	// canonical hash from the data they actually shipped and verify it
	// matches. Mismatch means the agent's canonicalisation diverged from
	// ours — a real bug we want to surface immediately rather than silently
	// store a hash that the next ping will reject.
	if hash := payload.Hashes.PackagesHash; sections.Packages && hash != "" {
		got, err := CanonicalPackagesHash(payload.Packages)
		if err != nil {
			reject(http.StatusInternalServerError, "hash computation failed")
			return
		}
		if got != hash {
			reject(http.StatusBadRequest, "packages hash mismatch")
			return
		}
	}
	if hash := payload.Hashes.ReposHash; sections.Repos && hash != "" {
		got, err := CanonicalReposHash(payload.Repositories)
		if err != nil {
			reject(http.StatusInternalServerError, "hash computation failed")
			return
		}
		if got != hash {
			reject(http.StatusBadRequest, "repos hash mismatch")
			return
		}
	}
	var interfaces []models.NetworkInterface
	var interfacesErr error
	if sections.Interfaces {
		interfaces, interfacesErr = decodeNetworkInterfaces(payload.NetworkInterfaces)
	}
	if hash := payload.Hashes.InterfacesHash; sections.Interfaces && hash != "" {
		if interfacesErr != nil {
			reject(http.StatusBadRequest, "invalid networkInterfaces")
			return
		}
		got, err := CanonicalInterfacesHash(interfaces)
		if err != nil {
			reject(http.StatusInternalServerError, "hash computation failed")
			return
		}
		if got != hash {
			reject(http.StatusBadRequest, "interfaces hash mismatch")
			return
		}
	}
	if hash := payload.Hashes.HostnameHash; sections.Hostname && hash != "" {
		got := CanonicalHostnameHash(payload.Hostname)
		if got != hash {
			reject(http.StatusBadRequest, "hostname hash mismatch")
			return
		}
	}

	// Wrap ProcessReport in WithRetry so transient 40P01 (deadlock) and 40001
	// (serialization) errors are automatically retried with backoff. Each
	// retry reruns the whole transaction from scratch — see the comment near
	// InsertUpdateHistory for why this is safe.
	had := h.interfacesBefore(r.Context(), host.ID, &payload, sections)
	var result *store.ProcessReportResult
	err = database.WithRetry(r.Context(), "process_report", database.RetryConfig{}, func(ctx context.Context) error {
		var procErr error
		result, procErr = h.reports.ProcessReport(ctx, host.ID, &payload, sections, payload.Hashes)
		return procErr
	})
	if err != nil {
		slog.Error("failed to process report", "host_id", host.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to update host"})
		return
	}

	h.matchHypervisorGuest(r.Context(), host, had, &payload, sections, interfaces)

	h.dropNodePermissions(r.Context(), host.ID, payload.HostPermissions)
	if perms := payload.HostPermissions.Normalised(); perms != nil {
		if err := h.hosts.SetAgentPermissions(r.Context(), host.ID, perms); err != nil {
			slog.Warn("failed to store agent permissions", "host_id", host.ID, "error", err)
		} else {
			h.noteWithdrawnPermissions(r, host.ID, host.FriendlyName, host.AgentPermissions, perms)
			h.permissionsChanged(r, host.ID, host.ApiID, host.AgentPermissions, perms)
			host.AgentPermissions = perms
		}
	}
	h.reboots.ObserveBoot(r.Context(), host, payload.BootTime)
	if h.postPatch != nil && host.AwaitingPostPatchReportRunID != nil {
		if len(payload.Sections) > 0 {
			h.postPatch.KeepAwaitingPostPatchReport(r.Context(), host)
		} else {
			h.postPatch.ResolvePostPatchReport(r.Context(), hostFromRequest(r), host, payload.NeedsReboot, reportAge(updateStart, &payload))
		}
	}
	if h.onCheckin != nil {
		h.onCheckin(r.Context(), host.ID, host.ApiID)
	}

	if h.schedQueue != nil {
		if t, err := queue.NewPolicySchedulerHostTask(hostFromRequest(r), host.ID); err == nil {
			if _, err := h.schedQueue.Enqueue(t); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
				slog.Warn("could not queue the policy check after a report", "host_id", host.ID, "error", err)
			}
		}
	}

	if sections.Packages {
		h.restateVulnerabilities(r, host.ID)
	}

	fullReportHostnameHash := ""
	if reportType == "full" && payload.Hostname != "" {
		fullReportHostnameHash = CanonicalHostnameHash(payload.Hostname)
	}
	h.observeAgentIdentity(r.Context(), host.ID, host.ReportedHostID, claimedHostID(payload.HostID),
		store.IdentityFingerprintState{
			Fingerprint:     host.IdentityFingerprint,
			PrevFingerprint: host.IdentityPrevFingerprint,
			ChangedAt:       host.IdentityFingerprintChangedAt,
			ConflictAt:      host.IdentityConflictAt,
		}, payload.MachineID, fullReportHostnameHash)

	resp := map[string]interface{}{
		"message":           "Host updated successfully",
		"packagesProcessed": result.PackagesProcessed,
		"updatesAvailable":  result.UpdatesAvailable,
		"securityUpdates":   result.SecurityUpdates,
		"hostId":            host.ID,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// ServeAgentVersion handles GET /api/v1/hosts/agent/version.
// Requires X-API-ID and X-API-KEY headers. Returns version info for agent auto-update (matches Node hostRoutes).
func (h *InstallHandler) ServeAgentVersion(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if err := recover(); err != nil {
			slog.Error("agent version handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()

	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}

	// Check auto_update settings
	settings, _ := h.settings.GetFirst(r.Context())
	patching, err := h.hosts.HasActivePatchRun(r.Context(), host.ID)
	if err != nil {
		slog.Warn("agent version: active patch run check failed", "host_id", host.ID, "error", err)
		patching = true
	}
	autoUpdateDisabled, autoUpdateDisabledReason := agentAutoUpdateGate(settings != nil && settings.AutoUpdate, host.AutoUpdate, patching)

	architecture := r.URL.Query().Get("arch")
	if architecture == "" {
		architecture = "amd64"
	}

	osParam := r.URL.Query().Get("os")
	if osParam == "" {
		osParam = inferHostOS(host.ExpectedPlatform, host.OSType)
	}

	validOss := map[string]bool{"linux": true, "freebsd": true, "windows": true, "darwin": true}
	if !validOss[osParam] {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid os. Must be one of: linux, freebsd, windows, darwin"})
		return
	}
	if osParam == "darwin" && !macOSAgentsEnabled(r.Context()) {
		writeMacOSAgentsDisabled(r.Context(), w)
		return
	}

	binaryName, supported := util.AgentBinaryName(osParam, architecture)
	if !supported {
		JSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("Invalid architecture for %s. Must be one of: %s",
				osParam, strings.Join(util.SupportedAgentArches(osParam), ", ")),
		})
		return
	}

	binDir := util.GetAgentsDir()
	binaryPath, err := util.SafePathUnderBase(binDir, binaryName)
	if err != nil {
		agentVersion := r.URL.Query().Get("currentVersion")
		if agentVersion == "" {
			agentVersion = "unknown"
		}
		JSON(w, http.StatusNotFound, map[string]interface{}{
			"error":                    fmt.Sprintf("Agent binary not found for %s/%s. Ensure %s exists in the agent binaries directory.", osParam, architecture, binaryName),
			"currentVersion":           agentVersion,
			"latestVersion":            nil,
			"hasUpdate":                false,
			"autoUpdateDisabled":       autoUpdateDisabled,
			"autoUpdateDisabledReason": autoUpdateDisabledReason,
			"architecture":             architecture,
			"agentType":                "go",
		})
		return
	}

	info, err := os.Stat(binaryPath)
	if err != nil || info.IsDir() {
		agentVersion := r.URL.Query().Get("currentVersion")
		if agentVersion == "" {
			agentVersion = "unknown"
		}
		JSON(w, http.StatusNotFound, map[string]interface{}{
			"error":                    fmt.Sprintf("Agent binary not found for %s/%s. Ensure %s exists in the agent binaries directory.", osParam, architecture, binaryName),
			"currentVersion":           agentVersion,
			"latestVersion":            nil,
			"hasUpdate":                false,
			"autoUpdateDisabled":       autoUpdateDisabled,
			"autoUpdateDisabledReason": autoUpdateDisabledReason,
			"architecture":             architecture,
			"agentType":                "go",
		})
		return
	}

	binaryInfo, err := util.GetAgentBinaryInfo(r.Context(), binaryPath)
	if err != nil {
		slog.Error("failed to read agent binary", "path", binaryPath, "error", err)
	}
	serverVersion := binaryInfo.Version
	if serverVersion == "" {
		agentVersion := r.URL.Query().Get("currentVersion")
		if agentVersion == "" {
			agentVersion = "unknown"
		}
		JSON(w, http.StatusNotFound, map[string]interface{}{
			"error":                    fmt.Sprintf("Could not determine version for binary %s", binaryName),
			"currentVersion":           agentVersion,
			"latestVersion":            nil,
			"hasUpdate":                false,
			"autoUpdateDisabled":       autoUpdateDisabled,
			"autoUpdateDisabledReason": autoUpdateDisabledReason,
			"architecture":             architecture,
			"agentType":                "go",
		})
		return
	}

	agentVersion := r.URL.Query().Get("currentVersion")
	if agentVersion == "" {
		agentVersion = serverVersion
	}
	agentVersion = strings.TrimPrefix(agentVersion, "v")
	serverVersionNorm := strings.TrimPrefix(serverVersion, "v")

	hasUpdate := util.CompareVersions(serverVersionNorm, agentVersion) > 0
	if autoUpdateDisabled {
		hasUpdate = false
	}

	downloadURL := fmt.Sprintf("/api/v1/hosts/agent/download?arch=%s&os=%s", architecture, osParam)
	resp := map[string]interface{}{
		"currentVersion":           agentVersion,
		"latestVersion":            serverVersionNorm,
		"hasUpdate":                hasUpdate,
		"autoUpdateDisabled":       autoUpdateDisabled,
		"autoUpdateDisabledReason": autoUpdateDisabledReason,
		"downloadUrl":              downloadURL,
		"releaseNotes":             fmt.Sprintf("PatchMon Agent v%s", serverVersionNorm),
		"minServerVersion":         nil,
		"architecture":             architecture,
		"agentType":                "go",
		"hash":                     binaryInfo.Hash,
	}
	if sig := util.AgentSignature(binaryPath, binaryInfo.Hash); sig != "" {
		resp["signature"] = sig
	}
	if bundle := util.ReadKeyBundle(filepath.Dir(binaryPath)); bundle != "" {
		resp["keyBundle"] = bundle
	}
	JSON(w, http.StatusOK, resp)
}

// ServeAgentDownload handles GET /api/v1/hosts/agent/download.
// Requires X-API-ID and X-API-KEY headers. Serves the agent binary for the given arch and os.
func (h *InstallHandler) ServeAgentDownload(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if err := recover(); err != nil {
			slog.Error("agent download handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()

	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}

	architecture := r.URL.Query().Get("arch")
	if architecture == "" {
		architecture = "amd64"
	}

	osParam := r.URL.Query().Get("os")
	if osParam == "" {
		osParam = inferHostOS(host.ExpectedPlatform, host.OSType)
	}

	validOss := map[string]bool{"linux": true, "freebsd": true, "windows": true, "darwin": true}
	if !validOss[osParam] {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid os. Must be one of: linux, freebsd, windows, darwin"})
		return
	}
	if osParam == "darwin" && !macOSAgentsEnabled(r.Context()) {
		writeMacOSAgentsDisabled(r.Context(), w)
		return
	}

	// Resolve binary directory: AGENT_BINARIES_DIR, then AGENTS_DIR, then "agents" in cwd
	binDir := os.Getenv("AGENT_BINARIES_DIR")
	if binDir == "" {
		binDir = os.Getenv("AGENTS_DIR")
	}
	if binDir == "" {
		binDir = "agents"
	}

	if format := r.URL.Query().Get("format"); format != "" {
		if format != "pkg" || osParam != "darwin" {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid format. Only format=pkg with os=darwin is supported"})
			return
		}
		serveMacOSPkg(w, r, binDir)
		return
	}

	binaryName, supported := util.AgentBinaryName(osParam, architecture)
	if !supported {
		JSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("Invalid architecture for %s. Must be one of: %s",
				osParam, strings.Join(util.SupportedAgentArches(osParam), ", ")),
		})
		return
	}
	binaryPath, err := util.SafePathUnderBase(binDir, binaryName)
	if err != nil {
		slog.Warn("agent binary path validation failed", "name", binaryName, "error", err)
		JSON(w, http.StatusNotFound, map[string]string{
			"error": fmt.Sprintf("Agent binary not found for %s/%s. Ensure %s exists in the agent binaries directory.", osParam, architecture, binaryName),
		})
		return
	}

	info, err := os.Stat(binaryPath)
	if err != nil || info.IsDir() {
		slog.Warn("agent binary not found", "path", binaryPath, "error", err)
		JSON(w, http.StatusNotFound, map[string]string{
			"error": fmt.Sprintf("Agent binary not found for %s/%s. Ensure %s exists in the agent binaries directory.", osParam, architecture, binaryName),
		})
		return
	}

	f, err := os.Open(binaryPath)
	if err != nil {
		slog.Error("failed to open agent binary", "path", binaryPath, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to serve agent binary"})
		return
	}
	defer func() { _ = f.Close() }()

	serveAgentBinary(w, r, binaryPath, info, f)
}

func agentAutoUpdateGate(serverAutoUpdate, hostAutoUpdate, patchRunActive bool) (bool, string) {
	switch {
	case !serverAutoUpdate && !hostAutoUpdate:
		return true, "Auto-update is disabled in server settings and for this host"
	case !serverAutoUpdate:
		return true, "Auto-update is disabled in server settings"
	case !hostAutoUpdate:
		return true, "Auto-update is disabled for this host"
	case patchRunActive:
		return true, store.PatchRunInProgressMessage
	}
	return false, ""
}

var agentCapabilities = []string{"wingetPinned", "wingetStoreApp"}
