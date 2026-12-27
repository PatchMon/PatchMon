package handler

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	macOSPackageManager = store.MacOSPackageManager
)

// MacOSDeps are the stores the macOS module's handlers use.
type MacOSDeps struct {
	Hosts     *store.HostsStore
	Settings  *store.SettingsStore
	Bootstrap *store.BootstrapStore
	Tokens    *store.AutoEnrollmentStore
	Log       *slog.Logger
}

// MacOSHooks are installed by the macOS module; an unset hook refuses its darwin-specific path,
// except ReenrolmentEvent: the notice is accepted and no notification is sent.
type MacOSHooks struct {
	Refusal        func(context.Context) map[string]any
	ServePkg       func(w http.ResponseWriter, r *http.Request, binDir string)
	EnrollmentCode func(w http.ResponseWriter, r *http.Request, d MacOSDeps)
	Profile        func(w http.ResponseWriter, r *http.Request, d MacOSDeps)
	// ReenrolmentEvent builds the notification for a re-enrolment; requestHost is the host the agent called.
	ReenrolmentEvent func(host *models.Host, n MacOSReenrolmentNotice, requestHost string) notifications.Event
}

var macOS MacOSHooks

// SetMacOS installs the macOS module hooks.
func SetMacOS(h MacOSHooks) {
	macOS = h
}

func macOSAgentsEnabled(ctx context.Context) bool {
	return macOS.Refusal != nil && macOS.Refusal(ctx) == nil
}

func writeMacOSAgentsDisabled(ctx context.Context, w http.ResponseWriter) {
	JSON(w, http.StatusPaymentRequired, macOSAgentsDisabledBody(ctx))
}

func macOSAgentsDisabledBody(ctx context.Context) map[string]any {
	if macOS.Refusal != nil {
		if body := macOS.Refusal(ctx); body != nil {
			return body
		}
	}
	return map[string]any{
		"error":  "macOS agents need a licence with the macOS module",
		"code":   "module_not_available",
		"module": "macos",
		"state":  "unlicensed",
	}
}

// macToolsRequested reports whether the install request opted in to installing Homebrew.
func macToolsRequested(r *http.Request) bool {
	v := r.URL.Query().Get("mac_tools")
	return v == "1" || v == "true"
}

func supportedAgentTargets(ctx context.Context) []string {
	targets := util.SupportedAgentTargets()
	if macOSAgentsEnabled(ctx) {
		return targets
	}
	return slices.DeleteFunc(targets, func(t string) bool { return strings.HasPrefix(t, "darwin-") })
}

// Names reach the agent as JSON and are matched against its inventory, never a shell, so "&" is safe here.
var macOSPackageNameRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@/ (),&-]*$`)

func isValidMacOSPackageName(s string) bool {
	return len(s) <= 256 &&
		macOSPackageNameRegex.MatchString(s) &&
		s == strings.TrimSpace(s) &&
		!strings.Contains(s, "..") &&
		!strings.Contains(s, "//")
}

func packageNameValidator(host *models.Host) func(string) bool {
	if host != nil && host.PackageManager != nil && *host.PackageManager == macOSPackageManager {
		return isValidMacOSPackageName
	}
	if host != nil && host.PackageManager != nil && *host.PackageManager == "apt" {
		return isValidAptPackageName
	}
	return isValidPackageName
}

func isMacOSHost(host *models.Host) bool {
	return host != nil && store.IsMacOSHost(host.PackageManager, host.OSType)
}

func patchAllDryRunSupported(host *models.Host) bool {
	return host != nil && (store.IsWindowsOSType(host.OSType) || isMacOSHost(host))
}

type complianceAction int

const (
	complianceActionInstallScanner complianceAction = iota
	complianceActionUpgradeSSG
	complianceActionRemediate
)

// builtInScannerRefusal explains why an action does not apply to a host whose scanner is part of the agent.
func builtInScannerRefusal(host *models.Host, action complianceAction) string {
	if host != nil && store.IsWindowsOSType(host.OSType) {
		return windowsComplianceRefusal(action)
	}
	if !isMacOSHost(host) {
		return ""
	}
	switch action {
	case complianceActionInstallScanner:
		return "macOS hosts need no scanner install: mSCP checks are built into the agent"
	case complianceActionUpgradeSSG:
		return "macOS hosts use NIST mSCP content built into the agent, not SSG content"
	case complianceActionRemediate:
		return "Remediation is not supported for macOS in this release"
	}
	return ""
}

func windowsComplianceRefusal(action complianceAction) string {
	switch action {
	case complianceActionInstallScanner:
		return "Windows hosts need no scanner install: the checks are built into the agent"
	case complianceActionUpgradeSSG:
		return "Windows hosts use the baseline built into the agent, not SSG content"
	case complianceActionRemediate:
		return "Fixing settings is not supported on Windows in this release"
	}
	return ""
}

func serveMacOSPkg(w http.ResponseWriter, r *http.Request, binDir string) {
	if !macOSAgentsEnabled(r.Context()) || macOS.ServePkg == nil {
		writeMacOSAgentsDisabled(r.Context(), w)
		return
	}
	macOS.ServePkg(w, r, binDir)
}

// EnrollmentCode handles POST /api/v1/hosts/{hostId}/enrollment-code.
func (h *InstallHandler) EnrollmentCode(w http.ResponseWriter, r *http.Request) {
	if !macOSAgentsEnabled(r.Context()) || macOS.EnrollmentCode == nil {
		writeMacOSAgentsDisabled(r.Context(), w)
		return
	}
	macOS.EnrollmentCode(w, r, MacOSDeps{Hosts: h.hosts, Settings: h.settings, Bootstrap: h.bootstrap, Log: h.log})
}

// MacOSProfile handles POST /api/v1/auto-enrollment/tokens/{tokenId}/macos-profile.
func (h *AutoEnrollmentHandler) MacOSProfile(w http.ResponseWriter, r *http.Request) {
	if !macOSAgentsEnabled(r.Context()) || macOS.Profile == nil {
		writeMacOSAgentsDisabled(r.Context(), w)
		return
	}
	macOS.Profile(w, r, MacOSDeps{Settings: h.settings, Tokens: h.tokens, Log: h.log})
}
