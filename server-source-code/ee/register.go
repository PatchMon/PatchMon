// Package ee wires the PatchMon Enterprise modules into the server.
package ee

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/ee/macos"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/fleet"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/ee/vuln"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Register adds the Enterprise modules and limits to the licence registry and installs their hooks.
func Register(lic *license.Service) {
	macos.Register(lic)
	license.RegisterModule("pmvas", "CVE scanning", "Vulnerability assessment per host")
	license.RegisterModule("msp", "MSP mode", "Manage many customers from one server")
	license.RegisterModule("msp_clients", "Client logins", "Let customers sign in and see only their own hosts")
	license.RegisterLimit(license.LimitInfo{Key: "pmvas", Label: license.CombinedHostsLabel, Module: "pmvas", External: true,
		Usage: func(ctx context.Context, tx store.SeatTx) (int, error) { return tx.MacOrVulnHosts(ctx) },
		Alone: &license.AloneUse{Label: license.CVEHostsLabel, Usage: func(ctx context.Context, tx store.SeatTx) (int, error) { return tx.CVEHosts(ctx) }}})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_scans_day", Label: "CVE scans per host per day", Module: "pmvas", External: true})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_lookups_month", Label: "CVE lookups per month", Module: "pmvas", Pooled: true})
	license.RegisterLimit(license.LimitInfo{Key: "pmvas_live", Label: "CVE live updates", Module: "pmvas", Flag: true, Running: vuln.LiveUpdatesRunning})
	license.RegisterCVEService(vuln.ServiceURL)
	vuln.Register(lic)
	msp.Register(lic)
	clientscope.Install(msp.NewScopeHook(lic))
	fleet.Register(lic)
	workspace.Register()
}
