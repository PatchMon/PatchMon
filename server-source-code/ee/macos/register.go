// Package macos is the macOS agent module: enrolment profiles, enrolment codes, the installer package and its licence limit.
package macos

import (
	"context"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Module is the licence module key of the macOS agent.
const Module = "macos"

// Register adds the macos module and limit to the licence registry and installs the darwin hooks.
func Register(lic *license.Service) {
	license.RegisterModule(Module, "macOS agent", "Monitor and patch Macs")
	license.RegisterLimit(license.LimitInfo{
		Key:      Module,
		Label:    "macOS agents",
		Module:   Module,
		Usage:    darwinHosts,
		Consumes: isMac,
		Combined: &license.CombinedLimit{Key: "pmvas", Label: license.CombinedHostsLabel,
			Usage: func(ctx context.Context, tx store.SeatTx, exceptHostID string) (int, error) {
				return tx.MacOrVulnHostsExcept(ctx, exceptHostID)
			}},
		Mark: func(ctx context.Context, tx store.SeatTx, hostID string) error {
			return tx.MarkExpectedPlatform(ctx, hostID, "darwin")
		},
	})
	license.RegisterUIFlag("mac_agents", func(e license.Entitlements) string {
		if e.Module(Module) == license.ModuleActive {
			return "licensed"
		}
		return "unlicensed"
	})
	handler.SetMacOS(hooks(lic))
}

func hooks(lic *license.Service) handler.MacOSHooks {
	return handler.MacOSHooks{
		Refusal: func(ctx context.Context) map[string]any {
			if lic == nil {
				return map[string]any{"error": "macOS agents need a licence with the macOS module", "code": "module_not_available", "module": Module, "state": "unlicensed"}
			}
			if ref := lic.Refuse(ctx, Module); ref != nil {
				return ref.Body
			}
			return nil
		},
		ServePkg:         servePkg,
		EnrollmentCode:   enrollmentCode,
		Profile:          profile,
		ReenrolmentEvent: buildReenrolmentEvent,
	}
}

func darwinHosts(ctx context.Context, tx store.SeatTx) (int, error) {
	by, err := tx.PlatformCounts(ctx)
	if err != nil {
		return 0, err
	}
	return by["darwin"], nil
}

func isMac(h *models.Host) bool {
	if h == nil {
		return false
	}
	if store.IsMacOSHost(h.PackageManager, h.OSType) {
		return true
	}
	if h.ExpectedPlatform != nil {
		ep := strings.ToLower(*h.ExpectedPlatform)
		return ep == "darwin" || ep == "macos"
	}
	return false
}
