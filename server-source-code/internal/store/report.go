package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ExtractIPFromInterface returns the first global IPv4 address on the named interface in
// networkInterfaces JSON, falling back to the first global IPv6. Empty if none or on parse error.
func ExtractIPFromInterface(networkInterfaces []byte, interfaceName string) string {
	if len(networkInterfaces) == 0 || interfaceName == "" {
		return ""
	}
	var ifaces []map[string]interface{}
	if err := json.Unmarshal(networkInterfaces, &ifaces); err != nil {
		return ""
	}
	for _, iface := range ifaces {
		name, _ := iface["name"].(string)
		if name != interfaceName {
			continue
		}
		addrs, ok := iface["addresses"].([]interface{})
		if !ok {
			return ""
		}
		var ipv6Fallback string
		for _, a := range addrs {
			addrMap, ok := a.(map[string]interface{})
			if !ok {
				continue
			}
			family, _ := addrMap["family"].(string)
			addr, _ := addrMap["address"].(string)
			ip := net.ParseIP(addr)
			if ip == nil || !ip.IsGlobalUnicast() {
				continue
			}
			switch family {
			case "inet":
				return addr
			case "inet6":
				if ipv6Fallback == "" {
					ipv6Fallback = addr
				}
			}
		}
		return ipv6Fallback
	}
	return ""
}

// ReportStore processes agent host reports (packages, system info).
type ReportStore struct {
	db database.DBProvider
}

// NewReportStore creates a new report store.
func NewReportStore(db database.DBProvider) *ReportStore {
	return &ReportStore{db: db}
}

// ReportPackage is a single package from the agent report.
type ReportPackage struct {
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	Category         string  `json:"category"`
	CurrentVersion   string  `json:"currentVersion"`
	AvailableVersion *string `json:"availableVersion"`
	NeedsUpdate      bool    `json:"needsUpdate"`
	IsSecurityUpdate bool    `json:"isSecurityUpdate"`
	SourceRepository string  `json:"sourceRepository,omitempty"`
	// WUA fields - only set for Category="Windows Update" entries
	WUAGuid           string   `json:"wuaGuid,omitempty"`
	WUAKb             string   `json:"wuaKb,omitempty"`
	WUASeverity       string   `json:"wuaSeverity,omitempty"`
	WUACategories     []string `json:"wuaCategories,omitempty"`
	WUASupportURL     string   `json:"wuaSupportUrl,omitempty"`
	WUARevisionNumber int32    `json:"wuaRevisionNumber,omitempty"`
	WUABrowseOnly     bool     `json:"wuaBrowseOnly,omitempty"`
	WUAType           string   `json:"wuaType,omitempty"`
	WingetID          string   `json:"wingetId,omitempty"`
	WingetPinned      bool     `json:"wingetPinned,omitempty"`
	WingetStoreApp    bool     `json:"wingetStoreApp,omitempty"`
	// macOS (Homebrew) metadata, stored only for macOS hosts.
	Homepage           string `json:"homepage,omitempty"`
	Deprecated         bool   `json:"deprecated,omitempty"`
	Disabled           bool   `json:"disabled,omitempty"`
	DeprecationReason  string `json:"deprecationReason,omitempty"`
	AutoUpdates        bool   `json:"autoUpdates,omitempty"`
	InstalledOnRequest *bool  `json:"installedOnRequest,omitempty"`
}

// ReportRepository is a single repository from the agent report.
type ReportRepository struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Distribution string `json:"distribution"`
	Components   string `json:"components"`
	RepoType     string `json:"repoType"`
	IsEnabled    bool   `json:"isEnabled"`
	IsSecure     bool   `json:"isSecure"`
}

// ReportPayload is the agent's report payload (subset of fields we process).
type ReportPayload struct {
	Packages               []ReportPackage    `json:"packages"`
	Repositories           []ReportRepository `json:"repositories"`
	OSType                 string             `json:"osType"`
	OSVersion              string             `json:"osVersion"`
	Hostname               string             `json:"hostname"`
	IP                     string             `json:"ip"`
	Architecture           string             `json:"architecture"`
	AgentVersion           string             `json:"agentVersion"`
	MachineID              string             `json:"machineId"`
	HostID                 string             `json:"hostId,omitempty"`
	ConfigVersion          string             `json:"configVersion,omitempty"`
	KernelVersion          string             `json:"kernelVersion"`
	InstalledKernelVersion string             `json:"installedKernelVersion"`
	SELinuxStatus          string             `json:"selinuxStatus"`
	SystemUptime           string             `json:"systemUptime"`
	// BootTime, when present, is the host's boot instant (UTC) as collected
	// by the agent. Persists to hosts.boot_time so the frontend can compute
	// live uptime. Agents pre-dating this field will omit it.
	BootTime          *time.Time              `json:"bootTime,omitempty"`
	LoadAverage       []float64               `json:"loadAverage"`
	CPUModel          string                  `json:"cpuModel"`
	CPUCores          int                     `json:"cpuCores"`
	RAMInstalled      float64                 `json:"ramInstalled"`
	SwapSize          float64                 `json:"swapSize"`
	DiskDetails       json.RawMessage         `json:"diskDetails"`
	GatewayIP         string                  `json:"gatewayIp"`
	DNSServers        []string                `json:"dnsServers"`
	NetworkInterfaces json.RawMessage         `json:"networkInterfaces"`
	ExecutionTime     float64                 `json:"executionTime"`
	NeedsReboot       bool                    `json:"needsReboot"`
	RebootReason      string                  `json:"rebootReason"`
	InstallWarning    *string                 `json:"installWarning,omitempty"`
	PackageManager    string                  `json:"packageManager"`
	HostPermissions   *models.HostPermissions `json:"host_permissions,omitempty"`
	// Sections, when non-nil, restricts which top-level blocks the server
	// processes. Empty / absent means "full report" for backwards compatibility
	// with old agents.
	Sections []string `json:"sections,omitempty"`
	// Hashes carries the agent-computed canonical hashes for the sections it
	// included. Server validates them against its own canonicalisation and
	// stores them on the host row so the next ping can be hash-gated.
	Hashes ReportHashes `json:"hashes,omitempty"`
	// AgentExecutionMs is the agent-side data-collection wall-clock time in
	// milliseconds. Optional (older agents may omit it); when present it is
	// stored on the matching update_history row so the Agent Activity UI can
	// show "agent took N ms" alongside the server-processing duration.
	AgentExecutionMs *int `json:"agentExecutionMs,omitempty"`
	// WindowsUpdatesOmitted means the agent left its Windows Update rows out of this report
	// (it could not scan during a patch run); the host's stored ones are kept.
	WindowsUpdatesOmitted bool `json:"windowsUpdatesOmitted,omitempty"`
	// SizeBytes is the size of the request, set by the handler.
	SizeBytes int64 `json:"-"`
}

// ReportHashes is the four "main report" canonical hashes the agent ships
// alongside a (possibly partial) /hosts/update payload. Docker and compliance
// hashes flow through their own endpoints — see the dedicated handlers.
type ReportHashes struct {
	PackagesHash   string `json:"packagesHash,omitempty"`
	ReposHash      string `json:"reposHash,omitempty"`
	InterfacesHash string `json:"interfacesHash,omitempty"`
	HostnameHash   string `json:"hostnameHash,omitempty"`
}

// ProcessReportResult is the result of processing a host report.
type ProcessReportResult struct {
	PackagesProcessed int
	UpdatesAvailable  int
	SecurityUpdates   int
}

// AgentActivityInsert is the thin set of fields the synchronous "side-channel"
// handlers (ping, docker integration, compliance scan) write to update_history
// for the Agent Activity feed. The full /hosts/update path goes through
// ProcessReport directly and uses its own InsertUpdateHistory call inside the
// transaction.
type AgentActivityInsert struct {
	HostID            string
	ReportType        string // "ping" | "docker" | "compliance"
	SectionsSent      []string
	SectionsUnchanged []string
	PayloadSizeKb     *float64
	ServerProcessing  *float64 // store unit is seconds (matches execution_time legacy)
	AgentExecutionMs  *int
	Status            string  // "success" | "error"
	ErrorMessage      *string // optional human-readable failure reason
}

// InsertActivityRow inserts a single non-/hosts/update agent comm row into
// update_history. Used by the ping handler, docker integration handler, and
// compliance handler so the Agent Activity feed shows every cycle (not just
// full/partial reports). Failure here is intentionally non-fatal at the call
// site — the activity row is a UI nicety, not part of the core data path.
func (s *ReportStore) InsertActivityRow(ctx context.Context, in AgentActivityInsert) error {
	d := s.db.DB(ctx)
	sectionsSent := in.SectionsSent
	if sectionsSent == nil {
		sectionsSent = []string{}
	}
	sectionsUnchanged := in.SectionsUnchanged
	if sectionsUnchanged == nil {
		sectionsUnchanged = []string{}
	}
	var agentExec *int32
	if in.AgentExecutionMs != nil {
		v := int32(*in.AgentExecutionMs)
		agentExec = &v
	}
	return d.Queries.InsertUpdateHistory(ctx, db.InsertUpdateHistoryParams{
		ID:                uuid.New().String(),
		HostID:            in.HostID,
		PackagesCount:     0,
		SecurityCount:     0,
		TotalPackages:     nil,
		PayloadSizeKb:     in.PayloadSizeKb,
		ExecutionTime:     in.ServerProcessing,
		Status:            in.Status,
		ErrorMessage:      in.ErrorMessage,
		ReportType:        in.ReportType,
		SectionsSent:      sectionsSent,
		SectionsUnchanged: sectionsUnchanged,
		AgentExecutionMs:  agentExec,
	})
}

// ReportSections selects which top-level blocks ProcessReport will write.
// Empty (zero value) means "everything" — used by old agents whose payloads
// have no Sections discriminator.
type ReportSections struct {
	Packages   bool
	Repos      bool
	Interfaces bool
	Hostname   bool
}

// FullReport is the all-true ReportSections used for backwards-compatible
// full-payload reports.
func FullReport() ReportSections {
	return ReportSections{
		Packages:   true,
		Repos:      true,
		Interfaces: true,
		Hostname:   true,
	}
}

// SectionsFromList parses a section-name list (closed set per
// models.AllSections) into a ReportSections struct. Unknown names are
// silently ignored — caller should pre-validate against AllSections.
func SectionsFromList(names []string) ReportSections {
	var s ReportSections
	for _, n := range names {
		switch n {
		case "packages":
			s.Packages = true
		case "repos":
			s.Repos = true
		case "interfaces":
			s.Interfaces = true
		case "hostname":
			s.Hostname = true
		}
	}
	return s
}

// mainSectionsFromSections returns the section identifiers (closed set) the
// agent shipped fresh data for. Used to populate update_history.sections_sent
// for the Agent Activity feed.
func mainSectionsFromSections(s ReportSections) []string {
	out := []string{}
	if s.Packages {
		out = append(out, "packages")
	}
	if s.Repos {
		out = append(out, "repos")
	}
	if s.Interfaces {
		out = append(out, "interfaces")
	}
	if s.Hostname {
		out = append(out, "hostname")
	}
	return out
}

// mainSectionsUnchanged returns the main-report section identifiers NOT in
// `sent`. Drives the "Skipped" chip rendering in the Agent Activity UI.
func mainSectionsUnchanged(sent []string) []string {
	all := []string{"packages", "repos", "interfaces", "hostname"}
	in := make(map[string]struct{}, len(sent))
	for _, s := range sent {
		in[s] = struct{}{}
	}
	out := make([]string, 0, len(all))
	for _, s := range all {
		if _, ok := in[s]; !ok {
			out = append(out, s)
		}
	}
	return out
}

// sortReportInputs sorts payload.Packages and payload.Repositories in-place
// using the same key order the SQL bulk-upsert paths use. Concurrent host
// reports against the shared `packages` and `repositories` tables therefore
// acquire row-locks in the same order, eliminating the 40P01 deadlocks
// observed in production at 100+ hosts.
//
// Mutation is in-place. Note that ProcessReport is wrapped in
// database.WithRetry at the handler layer, so on a 40P01 / 40001 retry this
// function may be called multiple times with the same payload pointer. That
// is safe and intentional: re-sorting an already-sorted slice is an O(n)
// no-op for slices.SortStableFunc, and dedupePackagesByName below is also
// idempotent. Callers therefore do not need to copy the payload between
// retries.
func sortReportInputs(payload *ReportPayload) {
	// Packages: sort by name (UNIQUE column on packages table).
	slices.SortStableFunc(payload.Packages, func(a, b ReportPackage) int {
		return cmp.Compare(a.Name, b.Name)
	})
	// Repositories: sort by the natural uniqueness tuple
	// (URL, Distribution, Components) — even though there is no DB-level
	// UNIQUE constraint, this is what GetRepositoryByURLDistComponents
	// looks up, so it is the relevant lock-acquisition key.
	slices.SortStableFunc(payload.Repositories, func(a, b ReportRepository) int {
		return cmp.Or(
			cmp.Compare(a.URL, b.URL),
			cmp.Compare(a.Distribution, b.Distribution),
			cmp.Compare(a.Components, b.Components),
		)
	})
}

// ProcessReport processes an agent report: updates host, replaces packages,
// records history. The sections argument restricts which top-level blocks
// the function actually writes — useful for hash-gated partial reports.
// Pass FullReport() for the legacy full-report behaviour.
//
// hashes carries the agent-supplied canonical hashes for sections it
// included; the handler is responsible for validating these against its own
// canonicalisation BEFORE calling ProcessReport. Hashes for sections not in
// `sections` are written as nil (preserving the existing column value via
// COALESCE in the UpdateHostFromReport SQL).
func (s *ReportStore) ProcessReport(ctx context.Context, hostID string, payload *ReportPayload, sections ReportSections, hashes ReportHashes) (*ProcessReportResult, error) {
	d := s.db.DB(ctx)
	if payload.WindowsUpdatesOmitted {
		payload.Packages = withoutWindowsUpdates(payload.Packages)
	}
	counts := countReportPackages(payload.Packages)
	keptTotal := 0

	// Strip NUL and invalid UTF-8 before anything touches a query parameter.
	// Postgres cannot store either, and one bad byte from one Windows host
	// aborts that host's whole report. See sanitizeReportPayload for why this
	// sits here and not at the decode boundary.
	sanitizeReportPayload(payload)

	// Deterministic ordering eliminates cross-transaction lock-order
	// inversion that caused 40P01 deadlocks. See sortReportInputs.
	sortReportInputs(payload)

	// Postgres `ON CONFLICT ... DO UPDATE` cannot affect the same row twice
	// in one statement (cardinality_violation 21000). Agents in the wild
	// occasionally send duplicate package names — for example a malformed
	// dpkg/rpm cache or a race between two manager invocations on the host.
	// Deduplicate defensively before BulkUpsertPackages so a single noisy
	// agent cannot 21000 the entire report.
	//
	// Last-writer-wins matches the downstream COALESCE(EXCLUDED.x, packages.x)
	// semantics already applied per-column in BulkUpsertPackages: if a
	// duplicate carries a non-empty value the latter occurrence sets it.
	// The slice is already sorted by name, so we walk in that order and keep
	// the LAST occurrence of each name.
	if len(payload.Packages) > 1 {
		seen := make(map[string]int, len(payload.Packages))
		for i, p := range payload.Packages {
			seen[p.Name] = i // last wins
		}
		if len(seen) != len(payload.Packages) {
			deduped := make([]ReportPackage, 0, len(seen))
			for i, p := range payload.Packages {
				if seen[p.Name] == i {
					deduped = append(deduped, p)
				}
			}
			payload.Packages = deduped
		}
	}

	// Marshal JSONB fields (DiskDetails and NetworkInterfaces are already JSON from agent)
	// Validate JSON before sending - invalid JSON causes PostgreSQL "transaction aborted" errors
	var diskDetails, dnsServers, networkInterfaces, loadAverage []byte
	if len(payload.DiskDetails) > 0 && json.Valid(payload.DiskDetails) {
		diskDetails = payload.DiskDetails
	}
	if len(payload.DNSServers) > 0 {
		if b, err := json.Marshal(payload.DNSServers); err == nil {
			dnsServers = b
		}
	}
	if len(payload.NetworkInterfaces) > 0 && json.Valid(payload.NetworkInterfaces) {
		networkInterfaces = payload.NetworkInterfaces
	}
	if len(payload.LoadAverage) > 0 {
		if b, err := json.Marshal(payload.LoadAverage); err == nil {
			loadAverage = b
		}
	}

	// Build optional params for host update
	params := db.UpdateHostFromReportParams{
		ID: hostID,
	}
	if payload.MachineID != "" {
		params.MachineID = &payload.MachineID
	}
	if util.ValidConfigVersion(payload.ConfigVersion) {
		params.ConfigVersion = &payload.ConfigVersion
	}
	if util.ValidHostID(payload.HostID) {
		params.ReportedHostID = &payload.HostID
	}
	if payload.OSType != "" {
		params.OsType = &payload.OSType
	}
	if payload.OSVersion != "" {
		params.OsVersion = &payload.OSVersion
	}
	if sections.Hostname && payload.Hostname != "" {
		params.Hostname = &payload.Hostname
	}
	// If host has a primary interface set, derive IP from that interface in the report's network_interfaces.
	// Otherwise use payload.IP as before. Only runs when interfaces section is
	// being written; partial reports without interfaces leave hosts.ip alone.
	if sections.Interfaces && (payload.IP != "" || len(networkInterfaces) > 0) {
		derivedIP := ""
		host, err := d.Queries.GetHostByID(ctx, hostID)
		if err == nil && host.PrimaryInterface != nil && *host.PrimaryInterface != "" && len(networkInterfaces) > 0 {
			derivedIP = ExtractIPFromInterface(networkInterfaces, *host.PrimaryInterface)
		}
		if derivedIP == "" {
			derivedIP = payload.IP
		}
		if derivedIP != "" {
			params.Ip = &derivedIP
		}
	}
	if payload.Architecture != "" {
		params.Architecture = &payload.Architecture
	}
	if payload.AgentVersion != "" {
		params.AgentVersion = &payload.AgentVersion
	}
	if payload.CPUModel != "" {
		params.CpuModel = &payload.CPUModel
	}
	if payload.CPUCores > 0 {
		c := int32(payload.CPUCores)
		params.CpuCores = &c
	}
	if payload.RAMInstalled > 0 {
		params.RamInstalled = &payload.RAMInstalled
	}
	if payload.SwapSize >= 0 {
		params.SwapSize = &payload.SwapSize
	}
	if len(diskDetails) > 0 {
		params.DiskDetails = diskDetails
	}
	if payload.GatewayIP != "" {
		params.GatewayIp = &payload.GatewayIP
	}
	if sections.Interfaces && len(dnsServers) > 0 {
		params.DnsServers = dnsServers
	}
	if sections.Interfaces && len(networkInterfaces) > 0 {
		params.NetworkInterfaces = networkInterfaces
	}
	if payload.KernelVersion != "" {
		params.KernelVersion = &payload.KernelVersion
	}
	if payload.InstalledKernelVersion != "" {
		params.InstalledKernelVersion = &payload.InstalledKernelVersion
	}
	if payload.SELinuxStatus != "" {
		params.SelinuxStatus = &payload.SELinuxStatus
	}
	if payload.SystemUptime != "" {
		params.SystemUptime = &payload.SystemUptime
	}
	if payload.BootTime != nil {
		params.BootTime = pgtime.FromPtrTz(payload.BootTime)
	}
	if len(loadAverage) > 0 {
		params.LoadAverage = loadAverage
	}
	// needs_reboot / reboot_reason ride on a legacy FULL report only. A
	// hash-gated partial never carries them (sendPartialReport omits both), so
	// setting them unconditionally meant every partial overwrote the correct
	// values the ping had just written with `false` / NULL. The Reboot pill and
	// reboot alerts then flapped for a whole update_interval after every
	// package change. For partials, the ping metrics path is the sole writer.
	if len(payload.Sections) == 0 {
		params.NeedsReboot = &payload.NeedsReboot
		if payload.RebootReason != "" {
			params.RebootReason = &payload.RebootReason
		}
	}
	if sections.Packages && payload.PackageManager != "" {
		params.PackageManager = &payload.PackageManager
	}

	// Hash columns: only set the ones for sections we're actually writing.
	// COALESCE on the SQL side preserves the existing value for sections not
	// in this report, so a partial report never clobbers a sibling section's
	// hash.
	if sections.Packages && hashes.PackagesHash != "" {
		h := hashes.PackagesHash
		params.PackagesHash = &h
	}
	if sections.Repos && hashes.ReposHash != "" {
		h := hashes.ReposHash
		params.ReposHash = &h
	}
	if sections.Interfaces && hashes.InterfacesHash != "" {
		h := hashes.InterfacesHash
		params.InterfacesHash = &h
	}
	if sections.Hostname && hashes.HostnameHash != "" {
		h := hashes.HostnameHash
		params.HostnameHash = &h
	}
	// Stamp last_full_report_at whenever any section is being written. Used
	// by the operator UI / staleness alerts to surface hosts whose last
	// content delivery is too old.
	if sections.Packages || sections.Repos || sections.Interfaces || sections.Hostname {
		params.LastFullReportAt = pgtime.Now()
	}
	params.ClearReportRejection = sections.Packages

	tx, err := d.BeginLong(ctx)
	if err != nil {
		return nil, err
	}
	// Use uncancellable context for rollback so we always clean up even if request context is cancelled.
	// Otherwise the connection can be returned to the pool in an aborted state, causing 25P02 on subsequent requests.
	defer func() {
		rollbackCtx := context.WithoutCancel(ctx)
		_ = tx.Rollback(rollbackCtx)
	}()

	q := d.Queries.WithTx(tx)

	if err := q.UpdateHostFromReport(ctx, params); err != nil {
		return nil, fmt.Errorf("UpdateHostFromReport: %w", err)
	}
	if payload.InstallWarning != nil {
		if err := q.SetHostInstallWarning(ctx, db.SetHostInstallWarningParams{ID: hostID, InstallWarning: *payload.InstallWarning}); err != nil {
			return nil, fmt.Errorf("SetHostInstallWarning: %w", err)
		}
	}

	// Packages section: replace host_packages only when the agent claimed the
	// packages section. Without this guard a partial report (e.g. interfaces
	// only) would wipe the package list and reinsert nothing.
	if sections.Packages {
		if payload.WindowsUpdatesOmitted {
			kept, err := q.CountHostWindowsUpdateRows(ctx, hostID)
			if err != nil {
				return nil, fmt.Errorf("CountHostWindowsUpdateRows: %w", err)
			}
			counts = counts.plus(reportCounts{updates: int(kept.NeedsUpdate), security: int(kept.Security)})
			keptTotal = int(kept.Total)
			if err := q.DeleteHostPackagesExceptWindowsUpdates(ctx, hostID); err != nil {
				return nil, fmt.Errorf("DeleteHostPackagesExceptWindowsUpdates: %w", err)
			}
		} else if err := q.DeleteHostPackagesByHostID(ctx, hostID); err != nil {
			return nil, fmt.Errorf("DeleteHostPackagesByHostID: %w", err)
		}
	}

	payloadSizeKb := float64(payload.SizeBytes) / 1024

	// Process repositories BEFORE packages so we can build lookup maps for source repo attribution.
	reposByName := make(map[string]string)        // repo.Name -> repo ID
	reposByURLDistComp := make(map[string]string) // "url|dist|comp" -> repo ID
	reposByComponent := make(map[string]string)   // components -> repo ID

	// A repos section EXPLICITLY claimed in the payload's `sections` list is
	// authoritative even when the array is empty. An empty list is legitimate
	// (unsupported package manager, dnf parse soft-fail, or simply a host with
	// no configured repositories), and the handler now accepts it rather than
	// 400ing the whole bundled update. It has to actually converge on the empty
	// set: the stored repos_hash will be the hash of the empty list, so leaving
	// the old host_repositories rows in place would mean "in sync" per the hash
	// gate and permanently stale in reality.
	//
	// Scoped deliberately to the explicit-sections (hash-gated) path. A LEGACY
	// full report carries no `sections` list, and for those the long-standing
	// behaviour is to leave repositories untouched when the array is empty; that
	// is preserved here rather than changed as a side effect of this fix.
	reposClaimed := sections.Repos && len(payload.Sections) > 0
	if reposClaimed || (sections.Repos && len(payload.Repositories) > 0) {
		if err := q.DeleteHostRepositoriesByHostID(ctx, hostID); err != nil {
			return nil, fmt.Errorf("DeleteHostRepositoriesByHostID: %w", err)
		}
	}

	if sections.Repos && len(payload.Repositories) > 0 {
		// Deduplicate by url|distribution|components.
		uniqueRepos := make(map[string]ReportRepository)
		for _, r := range payload.Repositories {
			key := r.URL + "|" + r.Distribution + "|" + r.Components
			if _, ok := uniqueRepos[key]; !ok {
				uniqueRepos[key] = r
			}
		}
		// Iterate in sorted-key order so concurrent host reports take the
		// SELECT-then-INSERT path against `repositories` in the same order.
		// Plain map iteration is randomised in Go and would re-introduce
		// the lock-order inversion we just fixed for `packages`.
		repoKeys := make([]string, 0, len(uniqueRepos))
		for k := range uniqueRepos {
			repoKeys = append(repoKeys, k)
		}
		slices.Sort(repoKeys)

		for _, repoKey := range repoKeys {
			repoData := uniqueRepos[repoKey]
			// UpsertRepository (migration 000040 added the
			// (url, distribution, components) UNIQUE constraint that makes
			// this a true upsert) replaces the previous
			// GetRepositoryByURLDistComponents + InsertRepository
			// SELECT-then-INSERT. That two-step pattern had a TOCTOU race —
			// two concurrent reports could both see "no row" and both INSERT,
			// producing duplicate (url, distribution, components) rows — and
			// also cost an extra network round-trip per repository.
			desc := repoData.RepoType + " repository for " + repoData.Distribution
			repoID, err := upsertRepositoryResolvingID(ctx, q, db.UpsertRepositoryParams{
				ID:           uuid.New().String(),
				Name:         repoData.Name,
				Url:          repoData.URL,
				Distribution: repoData.Distribution,
				Components:   repoData.Components,
				RepoType:     repoData.RepoType,
				IsActive:     true,
				IsSecure:     repoData.IsSecure,
				Priority:     nil,
				Description:  &desc,
			})
			if err != nil {
				return nil, fmt.Errorf("UpsertRepository %s: %w", repoData.URL, err)
			}

			// Build lookup maps for package -> repo resolution
			reposByName[repoData.Name] = repoID
			key := repoData.URL + "|" + repoData.Distribution + "|" + repoData.Components
			reposByURLDistComp[key] = repoID
			// Also index by url|distribution with each individual component for APT.
			// APT sources.list stores multi-component entries like "main restricted universe multiverse"
			// but apt-cache policy returns a single component per source line.
			for _, comp := range strings.Fields(repoData.Components) {
				singleKey := repoData.URL + "|" + repoData.Distribution + "|" + comp
				if _, exists := reposByURLDistComp[singleKey]; !exists {
					reposByURLDistComp[singleKey] = repoID
				}
			}
			if repoData.Components != "" {
				reposByComponent[repoData.Components] = repoID
			}

			isEnabled := repoData.IsEnabled
			if err := q.InsertHostRepository(ctx, db.InsertHostRepositoryParams{
				ID:           uuid.New().String(),
				HostID:       hostID,
				RepositoryID: repoID,
				IsEnabled:    isEnabled,
			}); err != nil {
				return nil, fmt.Errorf("InsertHostRepository %s: %w", repoData.URL, err)
			}
		}
	}

	// Process packages with source repo attribution.
	//
	// Two single round-trips replace what used to be 2*N per-row INSERTs:
	//   1. BulkUpsertPackages: one INSERT...SELECT...ON CONFLICT against the
	//      shared `packages` table, returning (id, name) for each input row.
	//      Names are pre-sorted (above) so concurrent host reports acquire
	//      row locks in the same order, eliminating 40P01 deadlocks.
	//   2. BulkInsertHostPackages: one INSERT...SELECT into `host_packages`.
	//      DeleteHostPackagesByHostID has already cleared this host's rows,
	//      so no ON CONFLICT path is needed.
	if sections.Packages && len(payload.Packages) > 0 {
		macOS := IsMacOSHost(&payload.PackageManager, payload.OSType)
		upsertInput := payload.Packages
		if macOS {
			upsertInput = withoutCategories(payload.Packages)
		}
		pkgPayload, err := buildPackageUpsertPayload(upsertInput)
		if err != nil {
			return nil, fmt.Errorf("build package upsert payload: %w", err)
		}
		upserted, err := q.BulkUpsertPackages(ctx, pkgPayload)
		if err != nil {
			return nil, fmt.Errorf("BulkUpsertPackages: %w", err)
		}
		// Map name -> package ID for host_packages assembly. With the
		// no-op-skip WHERE on BulkUpsertPackages, RETURNING only emits rows
		// that actually fired DO UPDATE; the UNION ALL fallback returns
		// (id, name) for rows whose values were unchanged.
		// payload.Packages is deduped above so len(upserted) == len(packages).
		nameToID := make(map[string]string, len(upserted))
		for _, row := range upserted {
			nameToID[row.Name] = row.ID
		}
		// Neither half of that statement can see a row a concurrent report
		// committed after the statement's snapshot was taken, so a brand new
		// package name reported by two hosts at once can come back missing.
		// A separate statement reads at a fresh snapshot and resolves it.
		// Off the fast path: only runs when something is actually missing.
		if missing := missingPackageNames(payload.Packages, nameToID); len(missing) > 0 {
			resolved, err := q.GetPackageIDsByNames(ctx, missing)
			if err != nil {
				return nil, fmt.Errorf("GetPackageIDsByNames: %w", err)
			}
			for _, row := range resolved {
				nameToID[row.Name] = row.ID
			}
		}
		// buildHostPackagesPayload below is the real correctness check: it
		// errors if any payload.Packages name is still missing from nameToID.

		hpPayload, err := buildHostPackagesPayload(hostID, payload.Packages, nameToID,
			reposByName, reposByURLDistComp, reposByComponent, macOS)
		if err != nil {
			return nil, fmt.Errorf("build host_packages payload: %w", err)
		}
		if err := q.BulkInsertHostPackages(ctx, hpPayload); err != nil {
			return nil, fmt.Errorf("BulkInsertHostPackages: %w", err)
		}
	}

	totalPkg := int32(len(payload.Packages) + keptTotal)
	execTime := payload.ExecutionTime
	// Discriminate full vs partial for the Agent Activity feed: a payload
	// without a Sections list is a legacy/full report, anything that arrived
	// with a Sections list is treated as a partial even if every section is
	// claimed (the agent voluntarily told us it's a /hosts/update follow-up
	// to a hash-gated ping).
	reportType := "full"
	if len(payload.Sections) > 0 {
		reportType = "partial"
	}
	sectionsSent := mainSectionsFromSections(sections)
	sectionsUnchanged := mainSectionsUnchanged(sectionsSent)
	var agentExecMs *int32
	if payload.AgentExecutionMs != nil {
		v := int32(*payload.AgentExecutionMs)
		agentExecMs = &v
	}
	// Retry safety: if WithRetry re-runs ProcessReport after a 40P01/40001,
	// the BeginLong transaction is rolled back so this update_history row
	// never commits. Each attempt allocates a fresh id and Postgres NOW()
	// gives a fresh timestamp — exactly one history row will land per
	// successful commit. That re-allocation per attempt is intentional.
	if err := q.InsertUpdateHistory(ctx, db.InsertUpdateHistoryParams{
		ID:                uuid.New().String(),
		HostID:            hostID,
		PackagesCount:     int32(counts.updates),
		SecurityCount:     int32(counts.security),
		TotalPackages:     &totalPkg,
		PayloadSizeKb:     &payloadSizeKb,
		ExecutionTime:     &execTime,
		Status:            "success",
		ErrorMessage:      nil,
		ReportType:        reportType,
		SectionsSent:      sectionsSent,
		SectionsUnchanged: sectionsUnchanged,
		AgentExecutionMs:  agentExecMs,
	}); err != nil {
		return nil, fmt.Errorf("InsertUpdateHistory: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return &ProcessReportResult{
		PackagesProcessed: len(payload.Packages),
		UpdatesAvailable:  counts.updates,
		SecurityUpdates:   counts.security,
	}, nil
}

// upsertRepositoryResolvingID returns the canonical id for a reported
// repository, running UpsertRepository only when the row is absent or a column
// it would write actually differs.
//
// The read-first step is what keeps concurrent reports off each other. One
// repository row is shared by every host on a distro, and ON CONFLICT locks
// the conflicting tuple FOR NO KEY UPDATE before it evaluates the DO UPDATE
// WHERE — so even a no-op upsert holds that lock for the rest of the report
// transaction, which is where the host_packages delete and bulk insert happen.
// A plain read takes no lock.
//
// The trailing lookup covers the other direction: when the upsert did run and
// its skip-no-op WHERE suppressed RETURNING, because a concurrent report
// committed the same values after this statement's snapshot was taken. It has
// to be a separate statement to read at a fresh snapshot.
func upsertRepositoryResolvingID(ctx context.Context, q *db.Queries, params db.UpsertRepositoryParams) (string, error) {
	key := db.GetRepositoryByURLDistComponentsParams{
		Url:          params.Url,
		Distribution: params.Distribution,
		Components:   params.Components,
	}

	// Trade-off of the lock-free fast path: an unchanged report never touches
	// the repositories row, so nothing holds it for the rest of the
	// transaction. The daily CleanupOrphaned worker deletes repositories with
	// no host_repositories rows, so it can in principle remove this row between
	// the read below and the host_repositories insert, surfacing as an FK
	// violation. That needs a repository to be fleet-wide orphaned at the
	// instant a report attaches to it; the old unconditional upsert blocked it
	// by holding the row lock, at the cost of serialising the whole fleet.
	existing, err := q.GetRepositoryByURLDistComponents(ctx, key)
	switch {
	case err == nil:
		if repositoryRowMatches(existing, params) {
			return existing.ID, nil
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return "", fmt.Errorf("pre-check: %w", err)
	}

	repoID, err := q.UpsertRepository(ctx, params)
	if err == nil {
		return repoID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}

	existing, err = q.GetRepositoryByURLDistComponents(ctx, key)
	if err != nil {
		return "", fmt.Errorf("resolve unchanged repository: %w", err)
	}
	return existing.ID, nil
}

// repositoryRowMatches reports whether every column UpsertRepository's DO
// UPDATE would write already holds the reported value, applying the same
// COALESCE semantics as the SET clause (a nil reported description leaves the
// stored one alone, so it is not a difference).
func repositoryRowMatches(row db.GetRepositoryByURLDistComponentsRow, params db.UpsertRepositoryParams) bool {
	if row.Name != params.Name ||
		row.RepoType != params.RepoType ||
		row.IsActive != params.IsActive ||
		row.IsSecure != params.IsSecure {
		return false
	}
	if !equalPtr(row.Priority, params.Priority) {
		return false
	}
	return params.Description == nil || equalPtr(row.Description, params.Description)
}

func equalPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// missingPackageNames returns the distinct names in packages that have no
// entry in nameToID, in input order. Allocates nothing when none are missing.
func missingPackageNames(packages []ReportPackage, nameToID map[string]string) []string {
	var missing []string
	var seen map[string]struct{}
	for i := range packages {
		name := packages[i].Name
		if _, ok := nameToID[name]; ok {
			continue
		}
		if seen == nil {
			seen = make(map[string]struct{})
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		missing = append(missing, name)
	}
	return missing
}

// resolveSourceRepoID matches an agent's sourceRepository string to a repository ID
// using the lookup maps built during repo processing.
func resolveSourceRepoID(sourceRepo string, reposByName, reposByURLDistComp, reposByComponent map[string]string) *string {
	if sourceRepo == "" || sourceRepo == "local" || sourceRepo == "unknown" || sourceRepo == "foreign" || sourceRepo == "@System" {
		return nil
	}

	// Try exact name match first (DNF: "baseos", Pacman: "core", FreeBSD: "FreeBSD")
	if id, ok := reposByName[sourceRepo]; ok {
		return &id
	}

	// Try APT format: "http://deb.debian.org/debian bookworm/main"
	// Parse into URL + suite/component, reconstruct key
	if strings.Contains(sourceRepo, " ") {
		parts := strings.SplitN(sourceRepo, " ", 2)
		if len(parts) == 2 {
			url := parts[0]
			suiteComp := parts[1]
			// suiteComp format: "bookworm/main" or "bookworm-security/main"
			scParts := strings.SplitN(suiteComp, "/", 2)
			if len(scParts) == 2 {
				key := url + "|" + scParts[0] + "|" + scParts[1]
				if id, ok := reposByURLDistComp[key]; ok {
					return &id
				}
			}
		}
	}

	// Try component match (APK: "main", "community")
	if id, ok := reposByComponent[sourceRepo]; ok {
		return &id
	}

	return nil
}

// packageUpsertRow is the shape consumed by BulkUpsertPackages.
// Fields use omitempty so the JSON encoder emits `null` (not "") when the
// agent omits a value, which jsonb_to_recordset maps to SQL NULL — letting
// the COALESCE in the ON CONFLICT clause preserve the existing column value.
type packageUpsertRow struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Description   *string `json:"description,omitempty"`
	Category      *string `json:"category,omitempty"`
	LatestVersion *string `json:"latest_version,omitempty"`
}

// jsonRows is a jsonb parameter written row by row. It leaves <, > and & as they are: escaped, each takes six bytes.
type jsonRows struct {
	buf bytes.Buffer
	enc *json.Encoder
}

func newJSONRows(size int) *jsonRows {
	r := &jsonRows{}
	r.buf.Grow(size)
	r.buf.WriteByte('[')
	r.enc = json.NewEncoder(&r.buf)
	r.enc.SetEscapeHTML(false)
	return r
}

func (r *jsonRows) add(row any) error {
	if r.buf.Len() > 1 {
		r.buf.WriteByte(',')
	}
	return r.enc.Encode(row)
}

func (r *jsonRows) bytes() []byte {
	r.buf.WriteByte(']')
	return r.buf.Bytes()
}

// buildPackageUpsertPayload encodes the package list as a jsonb array suitable
// for the BulkUpsertPackages query. Caller must have already sorted Packages
// by Name; this function only assembles the JSON.
func buildPackageUpsertPayload(packages []ReportPackage) ([]byte, error) {
	size := 0
	for i := range packages {
		size += 256 + len(packages[i].Description)
	}
	rows := newJSONRows(size)
	// Duplicate names abort the whole upsert with Postgres 21000. The agent
	// should not send them, but the ingest must not be crashable by agent data.
	seen := make(map[string]struct{}, len(packages))
	for i := range packages {
		p := &packages[i]
		if _, dup := seen[p.Name]; dup {
			continue
		}
		seen[p.Name] = struct{}{}
		row := packageUpsertRow{
			ID:   uuid.New().String(),
			Name: p.Name,
		}
		if p.Description != "" {
			d := p.Description
			row.Description = &d
		}
		if p.Category != "" {
			c := p.Category
			row.Category = &c
		}
		if p.AvailableVersion != nil && *p.AvailableVersion != "" {
			row.LatestVersion = p.AvailableVersion
		}
		if err := rows.add(row); err != nil {
			return nil, err
		}
	}
	return rows.bytes(), nil
}

// hostPackageRow is the shape consumed by BulkInsertHostPackages.
//
// All nullable text columns use empty-string sentinels rather than omitempty
// because the SQL side reads via `elem->>'field'` (text accessor), which
// returns SQL NULL for missing keys but "" for present-but-empty strings.
// We always emit the key so the SELECT projection is uniform across rows;
// NULLIF in the SQL collapses "" to NULL.
//
// wua_categories is a JSON array (never a string) and uses omitempty so
// non-Windows rows omit it entirely; the SQL side uses jsonb_typeof to
// distinguish.
type hostPackageRow struct {
	ID                 string   `json:"id"`
	HostID             string   `json:"host_id"`
	PackageID          string   `json:"package_id"`
	CurrentVersion     string   `json:"current_version"`
	AvailableVersion   string   `json:"available_version"`
	NeedsUpdate        bool     `json:"needs_update"`
	IsSecurityUpdate   bool     `json:"is_security_update"`
	SourceRepositoryID string   `json:"source_repository_id"`
	WUAGuid            string   `json:"wua_guid"`
	WUAKb              string   `json:"wua_kb"`
	WUASeverity        string   `json:"wua_severity"`
	WUACategories      []string `json:"wua_categories,omitempty"`
	WUADescription     string   `json:"wua_description"`
	WUASupportURL      string   `json:"wua_support_url"`
	WUARevisionNumber  int32    `json:"wua_revision_number"`
	WingetID           string   `json:"winget_id"`
	WingetPinned       *bool    `json:"winget_pinned"`
	WingetStoreApp     *bool    `json:"winget_store_app"`
	WUABrowseOnly      *bool    `json:"wua_browse_only"`
	WUAUpdateType      string   `json:"wua_update_type"`
	InstalledOnRequest *bool    `json:"installed_on_request"`
	Homepage           string   `json:"homepage"`
	Deprecated         bool     `json:"deprecated"`
	Disabled           bool     `json:"disabled"`
	DeprecationReason  string   `json:"deprecation_reason"`
	AutoUpdates        bool     `json:"auto_updates"`
	Category           string   `json:"category"`
}

// buildHostPackagesPayload encodes host_packages rows as a jsonb array suitable
// for BulkInsertHostPackages. Rows are emitted in package_id order (defensive:
// since payload.Packages is already sorted by name and nameToID provides
// a stable mapping, the resulting order will be name-stable; the SQL ORDER BY
// package_id then enforces the on-disk insert order).
func buildHostPackagesPayload(
	hostID string,
	packages []ReportPackage,
	nameToID map[string]string,
	reposByName, reposByURLDistComp, reposByComponent map[string]string,
	macOS bool,
) ([]byte, error) {
	rows := newJSONRows(768 * len(packages))
	// As above: no ON CONFLICT here, so duplicates violate
	// UNIQUE(host_id, package_id). Kept in step with the upsert payload.
	seen := make(map[string]struct{}, len(packages))
	for i := range packages {
		p := &packages[i]
		if _, dup := seen[p.Name]; dup {
			continue
		}
		seen[p.Name] = struct{}{}
		pkgID, ok := nameToID[p.Name]
		if !ok {
			return nil, fmt.Errorf("no upserted ID for package %q", p.Name)
		}

		availableVersion := ""
		if p.AvailableVersion != nil {
			availableVersion = *p.AvailableVersion
		}
		sourceRepoID := ""
		if id := resolveSourceRepoID(p.SourceRepository, reposByName, reposByURLDistComp, reposByComponent); id != nil {
			sourceRepoID = *id
		}

		row := hostPackageRow{
			ID:                 uuid.New().String(),
			HostID:             hostID,
			PackageID:          pkgID,
			CurrentVersion:     p.CurrentVersion,
			AvailableVersion:   availableVersion,
			NeedsUpdate:        p.NeedsUpdate,
			IsSecurityUpdate:   p.IsSecurityUpdate,
			SourceRepositoryID: sourceRepoID,
		}
		if IsValidWingetID(p.WingetID) {
			row.WingetID = p.WingetID
			if p.WingetPinned {
				pinned := true
				row.WingetPinned = &pinned
			}
		}
		if p.WingetStoreApp {
			storeApp := true
			row.WingetStoreApp = &storeApp
		}
		if macOS && isMacOSCategory(p.Category) {
			row.Category = p.Category
		}
		if macOS && (isHomebrewCategory(p.Category) || p.Category == macOSAppStoreCategory) {
			row.Homepage = validPackageHomepage(p.Homepage)
		}
		if macOS && isHomebrewCategory(p.Category) {
			row.InstalledOnRequest = p.InstalledOnRequest
			row.Deprecated = p.Deprecated
			row.Disabled = p.Disabled
			row.AutoUpdates = p.AutoUpdates
			if p.Deprecated || p.Disabled {
				row.DeprecationReason = truncateRunes(strings.TrimSpace(p.DeprecationReason), maxPackageDeprecationReasonLen)
			}
		}

		// Windows Update entries carry WUA metadata. The agent flags them by
		// setting WUAGuid; we keep the same Go-side detection rule the
		// legacy InsertHostPackageWithWUA path used.
		if p.WUAGuid != "" {
			row.WUAGuid = p.WUAGuid
			row.WUAKb = p.WUAKb
			row.WUASeverity = p.WUASeverity
			row.WUADescription = p.Description // matches legacy: WuaDescription = pkg.Description
			row.WUASupportURL = p.WUASupportURL
			row.WUARevisionNumber = p.WUARevisionNumber
			if len(p.WUACategories) > 0 {
				row.WUACategories = p.WUACategories
			}
			browseOnly := p.WUABrowseOnly
			row.WUABrowseOnly = &browseOnly
			if p.WUAType == WUAUpdateTypeSoftware || p.WUAType == WUAUpdateTypeDriver || p.WUAType == WUAUpdateTypeFeature {
				row.WUAUpdateType = p.WUAType
			}
		}
		if err := rows.add(row); err != nil {
			return nil, err
		}
	}
	return rows.bytes(), nil
}

const (
	maxPackageHomepageLen          = 2048
	maxPackageDeprecationReasonLen = 512
)

const macOSAppStoreCategory = "app-store"

func isHomebrewCategory(category string) bool {
	return category == "formula" || category == "cask"
}

func isMacOSCategory(category string) bool {
	return isHomebrewCategory(category) || category == macOSAppStoreCategory || category == "macos-update"
}

func withoutCategories(packages []ReportPackage) []ReportPackage {
	out := make([]ReportPackage, len(packages))
	copy(out, packages)
	for i := range out {
		out[i].Category = ""
	}
	return out
}

func validPackageHomepage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxPackageHomepageLen || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

// windowsUpdateCategory is the package category the Windows agent gives every Windows Update row.
const windowsUpdateCategory = "Windows Update"

func withoutWindowsUpdates(pkgs []ReportPackage) []ReportPackage {
	out := pkgs[:0]
	for _, p := range pkgs {
		if p.Category != windowsUpdateCategory {
			out = append(out, p)
		}
	}
	return out
}

type reportCounts struct {
	updates, security int
}

func (c reportCounts) plus(o reportCounts) reportCounts {
	return reportCounts{updates: c.updates + o.updates, security: c.security + o.security}
}

func countReportPackages(pkgs []ReportPackage) reportCounts {
	var c reportCounts
	for _, p := range pkgs {
		if p.NeedsUpdate {
			c.updates++
		}
		if p.IsSecurityUpdate {
			c.security++
		}
	}
	return c
}
