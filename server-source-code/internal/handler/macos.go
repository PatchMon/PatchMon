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
	macOSPackageManager = "macos"
	macOSPkgFileName    = "PatchMonAgent.pkg"
)

// macOSAgentsEnabled is the single licensing seam for every darwin-specific path.
func macOSAgentsEnabled(_ context.Context) bool {
	return true
}

func writeMacOSAgentsDisabled(w http.ResponseWriter) {
	JSON(w, http.StatusForbidden, map[string]string{"error": "macOS agents are not enabled on this server"})
}

func supportedAgentTargets(ctx context.Context) []string {
	targets := util.SupportedAgentTargets()
	if macOSAgentsEnabled(ctx) {
		return targets
	}
	return slices.DeleteFunc(targets, func(t string) bool { return strings.HasPrefix(t, "darwin-") })
}

var macOSPackageNameRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@/ (),-]*$`)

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
	if host == nil {
		return false
	}
	return (host.PackageManager != nil && *host.PackageManager == macOSPackageManager) || isMacOSName(host.OSType)
}

func patchAllDryRunSupported(host *models.Host) bool {
	return host != nil && (store.IsWindowsOSType(host.OSType) || isMacOSHost(host))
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
