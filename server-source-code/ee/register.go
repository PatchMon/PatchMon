// Package ee wires the PatchMon Enterprise modules into the server.
package ee

import (
	"context"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Register adds the Enterprise module and limit keys to the licence registry and installs their gates.
func Register(lic *license.Service) {
	handler.SetMacOSGate(func(ctx context.Context) bool {
		return lic != nil && lic.Has(ctx, "macos") == license.ModuleActive
	})
	license.RegisterModule("macos", "macOS agent", "Monitor and patch Macs")
	license.RegisterModule("pmvas", "CVE scanning", "Vulnerability assessment per host")
	license.RegisterModule("msp", "MSP mode", "Manage many customers from one server")
	license.RegisterLimit(license.LimitInfo{
		Key:      "macos",
		Label:    "macOS agents",
		Module:   "macos",
		Usage:    darwinHosts,
		Consumes: isMac,
		Mark: func(ctx context.Context, tx store.SeatTx, hostID string) error {
			return tx.MarkExpectedPlatform(ctx, hostID, "darwin")
		},
	})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas", Label: "CVE scanning hosts", Module: "pmvas"})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_scans_day", Label: "CVE scans per host per day", Module: "pmvas"})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_lookups_month", Label: "CVE lookups per month", Module: "pmvas"})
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
