package handler

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	macOSPackageManager = store.MacOSPackageManager
	macOSPkgFileName    = "PatchMonAgent.pkg"
)

var macOSGate func(context.Context) bool

// SetMacOSGate installs the licence check for every darwin-specific path.
func SetMacOSGate(fn func(context.Context) bool) {
	macOSGate = fn
}

func macOSAgentsEnabled(ctx context.Context) bool {
	return macOSGate != nil && macOSGate(ctx)
}

func writeMacOSAgentsDisabled(w http.ResponseWriter) {
	JSON(w, http.StatusPaymentRequired, map[string]string{
		"error":  "macOS agents need a licence with the macOS module",
		"code":   "module_not_available",
		"module": "macos",
		"state":  "unlicensed",
	})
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

func macOSComplianceRefusal(host *models.Host, action complianceAction) string {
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

func serveMacOSPkg(w http.ResponseWriter, r *http.Request, binDir string) {
	if !macOSAgentsEnabled(r.Context()) {
		writeMacOSAgentsDisabled(w)
		return
	}
	notFound := func() {
		JSON(w, http.StatusNotFound, map[string]string{
			"error": "macOS installer package not found. Ensure " + macOSPkgFileName + " exists in the agent binaries directory.",
		})
	}
	pkgPath, err := util.SafePathUnderBase(binDir, macOSPkgFileName)
	if err != nil {
		slog.Warn("macOS pkg path validation failed", "error", err)
		notFound()
		return
	}
	info, err := os.Stat(pkgPath)
	if err != nil || info.IsDir() {
		notFound()
		return
	}
	f, err := os.Open(pkgPath)
	if err != nil {
		slog.Error("failed to open macOS pkg", "path", pkgPath, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to serve macOS installer package"})
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+macOSPkgFileName+`"`)
	http.ServeContent(w, r, macOSPkgFileName, info.ModTime(), f)
}
