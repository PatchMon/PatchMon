package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// PatchExplainer says how a host is patched and what stops a run now.
type PatchExplainer interface {
	ExplainHostPatching(ctx context.Context, hostID string) (*models.HostPatching, error)
}

type connectedAgents interface {
	GetConnectedApiIDs(scope string) []string
}

type effectivePolicies interface {
	ForHost(ctx context.Context, hostID string) (*policy.Effective, error)
}

type sources struct {
	explainer PatchExplainer
	agents    connectedAgents
	policies  effectivePolicies
}

func (s *Server) SetPatchExplainer(e PatchExplainer)   { s.sources.explainer = e }
func (s *Server) SetConnectedAgents(a connectedAgents) { s.sources.agents = a }
func (s *Server) SetPolicies(p effectivePolicies)      { s.sources.policies = p }

const (
	// Claude Code saves a longer result to a file instead of reading it.
	maxPageText = 48000

	maxListedGroups = 10
	maxHostGroups   = 50
)

var (
	errNoHost        = errors.New("host not found; call list_hosts to get host IDs")
	errNoHostGroup   = errors.New("no host group has this ID; call list_host_groups to get host group IDs")
	errPage          = errors.New("limit must be 1 to 100 and offset 0 to 1000000")
	errFilterTooLong = errors.New("a filter is too long: search and package names take 200 characters, os and IDs 100")
	errNeedsPackages = errors.New("has_updates, has_security_updates and sorting by updates need package data, which this connection cannot read: it needs the packages:read scope, and the user's role can_view_packages")
	errNoConnection  = errors.New("this server cannot tell which agents are connected; use reporting_state instead")
)

type pageInfo struct {
	Limit      int  `json:"limit"`
	Offset     int  `json:"offset"`
	Total      int  `json:"total" jsonschema:"Matches on all pages together"`
	HasMore    bool `json:"has_more"`
	NextOffset *int `json:"next_offset,omitempty" jsonschema:"offset for the next page"`
}

func page(limit, offset int) (int, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 || offset < 0 || offset > 1000000 {
		return 0, errPage
	}
	return limit, nil
}

func fit[T any](items []T, limit, offset, total int) ([]T, pageInfo) {
	size := 0
	for i := range items {
		raw, _ := json.Marshal(items[i])
		if size += len(raw) + 1; size > maxPageText && i > 0 {
			items = items[:i]
			break
		}
	}
	p := pageInfo{Limit: limit, Offset: offset, Total: total}
	if next := offset + len(items); len(items) > 0 && next < total {
		p.HasMore, p.NextOffset = true, &next
	}
	return items, p
}

func (s *Server) inventory() *store.MCPInventoryStore { return store.NewMCPInventoryStore(s.db) }

func (s *Server) knownHost(ctx context.Context, id string) error {
	if len(id) > 100 {
		return errNoHost
	}
	found, err := s.inventory().HostExists(ctx, id)
	if err != nil {
		return errors.New("unable to retrieve host")
	}
	if !found {
		return errNoHost
	}
	return nil
}

func (s *Server) knownGroup(ctx context.Context, id, failure string) error {
	if id == "" {
		return nil
	}
	if len(id) > 100 {
		return errFilterTooLong
	}
	_, err := store.NewHostGroupsStore(s.db).GetByID(ctx, id)
	if isNoRows(err) {
		return errNoHostGroup
	}
	if err != nil {
		return errors.New(failure)
	}
	return nil
}

func (s *Server) connectedIDs(ctx context.Context) ([]string, bool) {
	if s.sources.agents == nil {
		return []string{}, false
	}
	return s.sources.agents.GetConnectedApiIDs(hostctx.TenantHostKey(ctx)), true
}

type reportClock struct {
	now, stale, overdue time.Time
}

func (s *Server) clock(ctx context.Context) reportClock {
	now, interval := time.Now(), store.UpdateIntervalMinutesFromDB(ctx, s.db)
	return reportClock{now: now, stale: store.StaleCutoff(now, interval), overdue: store.OverdueCutoff(now, interval)}
}

const (
	statePending   = "pending"
	stateReporting = "reporting"
	stateOverdue   = "overdue"
	stateStale     = "stale"
)

var reportStates = []string{stateReporting, stateOverdue, stateStale, statePending}

// Keep the order of the CASE in ListMCPHosts and CountMCPHosts.
func (c reportClock) state(status string, lastReport time.Time) string {
	switch {
	case status == statePending:
		return statePending
	case lastReport.Before(c.stale):
		return stateStale
	case lastReport.Before(c.overdue):
		return stateOverdue
	}
	return stateReporting
}

type hostReported struct {
	Name      string  `json:"name"`
	Hostname  *string `json:"hostname"`
	OS        string  `json:"os"`
	OSVersion string  `json:"os_version"`
}

type groupName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type hostListed struct {
	hostReported
	Groups []groupName `json:"groups" jsonschema:"The first 10 groups by name; group_count says how many there are"`
}

type hostFacts struct {
	ID             string    `json:"id"`
	LastReport     time.Time `json:"last_report" jsonschema:"For a host that never reported, when it was added"`
	Status         string    `json:"status"`
	ReportingState string    `json:"reporting_state" jsonschema:"reporting; overdue: one interval without a report; stale: two intervals without a report; pending: never reported. The Hosts page in PatchMon also looks at the agent's connection, so it can show another label"`
	Connected      *bool     `json:"connected,omitempty" jsonschema:"Whether the agent holds a live connection to PatchMon now"`
	NeedsReboot    bool      `json:"needs_reboot"`
	HasPackageData *bool     `json:"has_package_data,omitempty" jsonschema:"False: no packages were ever reported, so zero updates means unknown"`
	Updates        *int      `json:"updates,omitempty"`
	Security       *int      `json:"security_updates,omitempty"`
	GroupCount     int       `json:"group_count"`
}

type hostView struct {
	hostFacts
	Untrusted hostListed `json:"untrusted"`
}

type hostsInput struct {
	Search             string `json:"search,omitempty" jsonschema:"Case-insensitive text in host name or hostname"`
	OS                 string `json:"os,omitempty" jsonschema:"Exact OS type filter, such as Debian GNU/Linux. Proxmox hosts have their own types: Proxmox VE, Proxmox Backup Server and Proxmox Mail Gateway"`
	GroupID            string `json:"group_id,omitempty" jsonschema:"Host group UUID from list_host_groups, not a name"`
	NeedsReboot        *bool  `json:"needs_reboot,omitempty" jsonschema:"Only hosts that do (true) or do not (false) need a reboot"`
	HasUpdates         *bool  `json:"has_updates,omitempty" jsonschema:"Only hosts with (true) or without (false) pending updates; false includes hosts that never reported packages. Needs packages:read"`
	HasSecurityUpdates *bool  `json:"has_security_updates,omitempty" jsonschema:"Only hosts with (true) or without (false) pending security updates; false includes hosts that never reported packages. Needs packages:read"`
	ReportingState     string `json:"reporting_state,omitempty" jsonschema:"Only hosts in this state: reporting, overdue (one interval without a report), stale (two or more) or pending (never reported). Goes by the time since the last report alone; the Hosts page in PatchMon also looks at the agent's connection, so the two can show different labels"`
	Connection         string `json:"connection,omitempty" jsonschema:"Only hosts whose agent is connected or offline now"`
	Sort               string `json:"sort,omitempty" jsonschema:"name (default), security_updates or updates (most first, needs packages:read), or last_report (oldest first)"`
	Limit              int    `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset             int    `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}

type hostsOutput struct {
	Hosts []hostView `json:"hosts"`
	pageInfo
	Stale         int    `json:"stale_hosts" jsonschema:"Of all matches, hosts without a report for two or more intervals: their data is old"`
	NeverReported int    `json:"never_reported_hosts" jsonschema:"Of all matches, hosts that never reported"`
	Notice        string `json:"untrusted_notice"`
}

type hostInput struct {
	HostID string `json:"host_id" jsonschema:"PatchMon host UUID from list_hosts"`
}

type activeRun struct {
	RunID  string `json:"run_id"`
	Status string `json:"status"`
}

type hostDetailReported struct {
	hostReported
	Groups         []groupName `json:"groups"`
	Architecture   *string     `json:"architecture"`
	Kernel         *string     `json:"kernel_version"`
	AgentVersion   *string     `json:"agent_version"`
	PackageManager *string     `json:"package_manager"`
	RebootReason   *string     `json:"reboot_reason"`
}

type hostDetail struct {
	hostFacts
	ReadOnly  bool               `json:"read_only" jsonschema:"True: PatchMon no longer accepts changes or patch runs for this host, because of the plan's host limit"`
	ActiveRun *activeRun         `json:"active_run,omitempty" jsonschema:"The patch run in progress, if any. Left out without the patching:read scope"`
	Untrusted hostDetailReported `json:"untrusted"`
}

type hostOutput struct {
	Host   hostDetail `json:"host"`
	Notice string     `json:"untrusted_notice"`
}

type groupsInput struct {
	Limit  int `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset int `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}

type nameOnly struct {
	Name string `json:"name"`
}

type groupView struct {
	ID        string   `json:"id"`
	Hosts     int64    `json:"host_count"`
	Untrusted nameOnly `json:"untrusted"`
}

type groupsOutput struct {
	Groups []groupView `json:"groups"`
	pageInfo
	Notice string `json:"untrusted_notice"`
}

type attentionInput struct {
	GroupID string `json:"group_id,omitempty" jsonschema:"Host group UUID from list_host_groups, not a name"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum items (1 to 100; default 50)"`
}

type attentionReasonText struct {
	Detail      string `json:"detail,omitempty"`
	RequestedBy string `json:"requested_by,omitempty"`
}

type attentionReason struct {
	Code      string               `json:"code" jsonschema:"offline (not connected, and no report for two or more intervals), failed_run, approval_yours, approval_waiting, security_updates or reboot_needed"`
	Count     *int                 `json:"count,omitempty"`
	At        *time.Time           `json:"at,omitempty"`
	Status    string               `json:"status,omitempty"`
	DryRun    bool                 `json:"dry_run,omitempty"`
	Untrusted *attentionReasonText `json:"untrusted,omitempty"`
}

type attentionItem struct {
	Kind      string            `json:"kind"`
	Severity  string            `json:"severity" jsonschema:"How PatchMon ranks the item, not the severity of a vulnerability"`
	HostID    string            `json:"host_id,omitempty"`
	RunID     string            `json:"run_id,omitempty"`
	At        *time.Time        `json:"at,omitempty"`
	Reasons   []attentionReason `json:"reasons"`
	Untrusted *nameOnly         `json:"untrusted,omitempty"`
}

type attentionSummary struct {
	TotalHosts          *int `json:"total_hosts,omitempty"`
	OfflineHosts        *int `json:"offline_hosts,omitempty" jsonschema:"Not connected, and no report for two or more intervals. The dashboard in PatchMon also counts hosts with an open host-down alert, so its number can be higher"`
	NotConnected        *int `json:"hosts_not_connected,omitempty" jsonschema:"Every host without a live agent connection now, also one that reported recently or never did; the same hosts as list_hosts with connection: offline"`
	SecurityUpdates     *int `json:"security_updates,omitempty"`
	HostsWithSecurity   *int `json:"hosts_with_security_updates,omitempty"`
	HostsNeedingUpdates *int `json:"hosts_needing_updates,omitempty"`
	HostsAwaitingData   *int `json:"hosts_awaiting_data,omitempty"`
	HostsNeedingReboot  *int `json:"hosts_needing_reboot,omitempty"`
	FailedRuns          *int `json:"failed_runs,omitempty" jsonschema:"Failed in the last 24 hours, without a later successful run on the host. list_patch_runs lists all failures"`
	AwaitingApproval    *int `json:"awaiting_approval,omitempty"`
}

type attentionOutput struct {
	Summary       attentionSummary `json:"summary" jsonschema:"Exact counts. Parts this connection cannot read are left out and named in not_included"`
	Stale         int              `json:"stale_hosts" jsonschema:"Hosts without a report for two or more intervals, connected or not: their data is old. The Hosts page in PatchMon also looks at the agent's connection, so its Stale count can differ"`
	NeverReported int              `json:"never_reported_hosts"`
	Items         []attentionItem  `json:"items" jsonschema:"Most urgent first, one item for each host"`
	Total         int              `json:"total" jsonschema:"Ranked items before limit"`
	HasMore       bool             `json:"has_more" jsonschema:"True: more needs attention than is listed. Use list_hosts or list_patch_runs for full lists"`
	NotIncluded   []string         `json:"not_included"`
	GeneratedAt   time.Time        `json:"generated_at"`
	Notice        string           `json:"untrusted_notice"`
}

var hostTools = []tool{
	define(tool{name: "list_hosts", title: "List hosts", category: "hosts", class: classRead, scopes: []string{HostsRead},
		description: "Find hosts across the fleet, with filters for group, OS, pending updates, reboot, reporting state and agent connection. Use it to answer which hosts need something. Package counts are included when the connection may read packages. Inventory is from the last agent report, not a live check." + hostDataNote,
	}, map[string][]string{"reporting_state": reportStates, "connection": {"connected", "offline"}, "sort": {"name", "security_updates", "updates", "last_report"}}, readHosts),
	define(tool{name: "get_host", title: "Get host", category: "hosts", class: classRead, scopes: []string{HostsRead},
		description: "Read one host's details: reporting state, groups, reboot reason, kernel, agent version, package manager, update counts, read-only state and the patch run in progress. IP addresses and notes are left out." + hostDataNote,
	}, nil, getHost),
	define(tool{name: "list_host_groups", title: "List host groups", category: "hosts", class: classRead, scopes: []string{HostsRead},
		description: "List host group IDs, names and member counts. Call it first when the user names a group: other tools take the group's ID." + hostDataNote,
	}, nil, listHostGroups),
	define(tool{name: "get_fleet_attention", title: "What needs attention", category: "hosts", class: classRead, scopes: []string{HostsRead}, permissions: []string{"can_view_dashboard"},
		description: "Show what needs attention now, most urgent first: offline hosts (no report for two or more intervals), failed patch runs of the last 24 hours without a later successful run on the host, runs waiting for approval, security updates and needed reboots, with exact counts. At most 10 hosts for each reason are ranked; use list_hosts and list_patch_runs for full lists. Hosts that lost their connection but reported recently are only counted, in hosts_not_connected; list_hosts with connection: offline lists them. Alerts are not included." + hostDataNote,
	}, nil, getFleetAttention),
}

func (a access) seesPackages() bool { return a.has(PackagesRead) }

func readHosts(ctx context.Context, c *caller, a access, in hostsInput) (hostsOutput, error) {
	var out hostsOutput
	limit, err := page(in.Limit, in.Offset)
	if err != nil {
		return out, err
	}
	if len(in.Search) > 200 || len(in.OS) > 100 {
		return out, errFilterTooLong
	}
	packages := a.seesPackages()
	if !packages && (in.HasUpdates != nil || in.HasSecurityUpdates != nil || in.Sort == "updates" || in.Sort == "security_updates") {
		return out, errNeedsPackages
	}
	const failure = "unable to retrieve hosts"
	if err := c.s.knownGroup(ctx, in.GroupID, failure); err != nil {
		return out, err
	}
	connected, live := c.s.connectedIDs(ctx)
	if in.Connection != "" && !live {
		return out, errNoConnection
	}
	clock := c.s.clock(ctx)
	filter := store.MCPHostFilter{
		Search: in.Search, OSType: in.OS, GroupID: in.GroupID, NeedsReboot: in.NeedsReboot, HasUpdates: in.HasUpdates, HasSecurityUpdates: in.HasSecurityUpdates,
		ReportingState: in.ReportingState, ConnectedAPIIDs: connected, StaleBefore: clock.stale, OverdueBefore: clock.overdue,
		WithPackages: packages, Sort: in.Sort, Limit: limit, Offset: in.Offset,
	}
	if in.Connection != "" {
		filter.Connected = boolPtr(in.Connection == "connected")
	}
	inventory := c.s.inventory()
	list, err := inventory.Hosts(ctx, filter)
	if err != nil {
		return out, errors.New(failure)
	}
	totals, err := inventory.HostTotals(ctx, filter)
	if err != nil {
		return out, errors.New(failure)
	}
	ids := make([]string, len(list))
	for i, h := range list {
		ids[i] = h.ID
	}
	groups, err := inventory.GroupsOf(ctx, ids, maxListedGroups)
	if err != nil {
		return out, errors.New(failure)
	}
	views := make([]hostView, 0, len(list))
	for _, h := range list {
		v := hostView{
			hostFacts: hostFacts{ID: h.ID, LastReport: h.LastUpdate, Status: h.Status, ReportingState: clock.state(h.Status, h.LastUpdate), NeedsReboot: h.NeedsReboot, GroupCount: groups[h.ID].Total},
			Untrusted: hostListed{hostReported: reportedHost(h), Groups: groupNames(groups[h.ID])},
		}
		if live {
			v.Connected = &h.Connected
		}
		if packages {
			v.HasPackageData, v.Updates, v.Security = &h.HasPackageData, &h.Updates, &h.SecurityUpdates
		}
		views = append(views, v)
	}
	out.Hosts, out.pageInfo = fit(views, limit, in.Offset, totals.Total)
	out.Stale, out.NeverReported, out.Notice = totals.Stale, totals.NeverReported, untrustedNotice
	return out, nil
}

func reportedHost(h store.MCPHost) hostReported {
	return hostReported{Name: clean(h.Name, capName), Hostname: cleanPtr(h.Hostname, capName), OS: clean(h.OSType, capOS), OSVersion: clean(h.OSVersion, capOS)}
}

func groupNames(g store.MCPHostGroups) []groupName {
	out := make([]groupName, 0, len(g.Groups))
	for _, one := range g.Groups {
		out = append(out, groupName{ID: one.ID, Name: clean(one.Name, capName)})
	}
	return out
}

func getHost(ctx context.Context, c *caller, a access, in hostInput) (hostOutput, error) {
	const failure = "unable to retrieve host"
	if err := c.s.knownHost(ctx, in.HostID); err != nil {
		return hostOutput{}, err
	}
	h, err := store.NewHostsStore(c.s.db).GetByID(ctx, in.HostID)
	if err != nil {
		return hostOutput{}, errors.New(failure)
	}
	if h == nil {
		return hostOutput{}, errNoHost
	}
	inventory := c.s.inventory()
	groups, err := inventory.GroupsOf(ctx, []string{h.ID}, maxHostGroups)
	if err != nil {
		return hostOutput{}, errors.New(failure)
	}
	v := hostDetail{
		hostFacts: hostFacts{ID: h.ID, LastReport: h.LastUpdate, Status: h.Status, ReportingState: c.s.clock(ctx).state(h.Status, h.LastUpdate),
			NeedsReboot: h.NeedsReboot != nil && *h.NeedsReboot, GroupCount: groups[h.ID].Total},
		ReadOnly: h.ReadOnlyAt != nil,
		Untrusted: hostDetailReported{
			hostReported: hostReported{Name: clean(h.FriendlyName, capName), Hostname: cleanPtr(h.Hostname, capName), OS: clean(h.OSType, capOS), OSVersion: clean(h.OSVersion, capOS)},
			Groups:       groupNames(groups[h.ID]), Architecture: cleanPtr(h.Architecture, capOS), Kernel: cleanPtr(h.KernelVersion, capVersion),
			AgentVersion: cleanPtr(h.AgentVersion, capVersion), PackageManager: cleanPtr(h.PackageManager, capOS), RebootReason: cleanLinePtr(h.RebootReason, capValue),
		},
	}
	if ids, live := c.s.connectedIDs(ctx); live {
		v.Connected = boolPtr(slices.Contains(ids, h.ApiID))
	}
	if a.seesPackages() {
		all, _, err := inventory.HostPackageCounts(ctx, h.ID, store.MCPPackageFilter{})
		if err != nil {
			return hostOutput{}, errors.New(failure)
		}
		updates, security, err := inventory.HostPackageCounts(ctx, h.ID, store.MCPPackageFilter{UpdatesOnly: true})
		if err != nil {
			return hostOutput{}, errors.New(failure)
		}
		v.HasPackageData, v.Updates, v.Security = boolPtr(all > 0), &updates, &security
	}
	if a.has(PatchingRead) {
		run, err := store.NewPatchRunsStore(c.s.db).ActiveRunForHost(ctx, h.ID)
		if err != nil {
			return hostOutput{}, errors.New(failure)
		}
		if run != nil {
			v.ActiveRun = &activeRun{RunID: run.ID, Status: run.Status}
		}
	}
	return hostOutput{Host: v, Notice: untrustedNotice}, nil
}

func listHostGroups(ctx context.Context, c *caller, _ access, in groupsInput) (groupsOutput, error) {
	var out groupsOutput
	limit, err := page(in.Limit, in.Offset)
	if err != nil {
		return out, err
	}
	list, err := c.s.inventory().HostGroups(ctx, limit, in.Offset)
	if err != nil {
		return out, errors.New("unable to retrieve groups")
	}
	total, err := c.s.inventory().HostGroupCount(ctx)
	if err != nil {
		return out, errors.New("unable to retrieve groups")
	}
	views := make([]groupView, 0, len(list))
	for _, g := range list {
		views = append(views, groupView{ID: g.ID, Hosts: g.Hosts, Untrusted: nameOnly{clean(g.Name, capName)}})
	}
	out.Groups, out.pageInfo = fit(views, limit, in.Offset, total)
	out.Notice = untrustedNotice
	return out, nil
}

const alertsNotIncluded = "alerts: no permission for assistants covers them yet; the user can open Alerts in PatchMon"

const failedRunPeriod = 24 * time.Hour

func getFleetAttention(ctx context.Context, c *caller, a access, in attentionInput) (attentionOutput, error) {
	const failure = "unable to work out what needs attention"
	out := attentionOutput{Items: []attentionItem{}, NotIncluded: []string{alertsNotIncluded}, Notice: untrustedNotice}
	limit, err := page(in.Limit, 0)
	if err != nil {
		return out, err
	}
	if err := c.s.knownGroup(ctx, in.GroupID, failure); err != nil {
		return out, err
	}
	clock := c.s.clock(ctx)
	connected, live := c.s.connectedIDs(ctx)
	p := store.AttentionParams{
		Now: clock.now, StaleBefore: clock.stale, FailedSince: clock.now.Add(-failedRunPeriod), ConnectedAPIIDs: connected, ViewerID: c.userID,
		IncludeHosts: true,
		OmitPackages: !a.seesPackages(), OmitRuns: !a.has(PatchingRead), GroupID: in.GroupID, CanApprove: a.perms.CanManagePatching, Cap: limit,
		MustDiffer: c.s.approverMustDiffer,
	}
	if !live {
		out.NotIncluded = append(out.NotIncluded, "connections: this server cannot tell which agents are connected")
	}
	if p.OmitPackages {
		out.NotIncluded = append(out.NotIncluded, "pending updates: this needs the packages:read scope and a role with can_view_packages")
	}
	if p.OmitRuns {
		out.NotIncluded = append(out.NotIncluded, "patch runs: this needs the patching:read scope")
	}
	found, err := store.NewAttentionStore(c.s.db).Get(ctx, p)
	if err != nil {
		return out, errors.New(failure)
	}
	totals, err := c.s.inventory().HostTotals(ctx, store.MCPHostFilter{GroupID: in.GroupID, StaleBefore: clock.stale, OverdueBefore: clock.overdue})
	if err != nil {
		return out, errors.New(failure)
	}
	sum := found.Summary
	out.Summary = attentionSummary{TotalHosts: sum.TotalHosts, OfflineHosts: sum.OfflineHosts, SecurityUpdates: sum.SecurityUpdates, HostsWithSecurity: sum.HostsWithSecurity,
		HostsNeedingUpdates: sum.HostsNeedingUpdates, HostsAwaitingData: sum.HostsAwaitingData, HostsNeedingReboot: sum.HostsNeedingReboot, FailedRuns: sum.FailedRuns, AwaitingApproval: sum.AwaitingApproval}
	if live {
		apart, err := c.s.inventory().HostTotals(ctx, store.MCPHostFilter{GroupID: in.GroupID, Connected: boolPtr(false), ConnectedAPIIDs: connected, StaleBefore: clock.stale, OverdueBefore: clock.overdue})
		if err != nil {
			return out, errors.New(failure)
		}
		out.Summary.NotConnected = &apart.Total
	}
	out.Stale, out.NeverReported, out.GeneratedAt = totals.Stale, totals.NeverReported, found.GeneratedAt
	views := make([]attentionItem, 0, len(found.Items))
	for _, it := range found.Items {
		views = append(views, attentionView(it))
	}
	items, _ := fit(views, limit, 0, found.Total)
	out.Items, out.Total = items, found.Total
	out.HasMore = found.Truncated || found.Total > len(items)
	return out, nil
}

func (s *Server) approverMustDiffer(ctx context.Context, hostID string) bool {
	if s.sources.policies == nil {
		return true
	}
	eff, err := s.sources.policies.ForHost(ctx, hostID)
	if errors.Is(err, policy.ErrHostNotFound) {
		return false
	}
	return err != nil || eff == nil || eff.Approval.ApproverMustDiffer
}

func attentionView(it store.AttentionItem) attentionItem {
	v := attentionItem{Kind: it.Kind, Severity: it.Severity, HostID: it.HostID, RunID: it.RunID, At: it.At, Reasons: make([]attentionReason, 0, len(it.Reasons)), Untrusted: &nameOnly{clean(it.Title, capName)}}
	for _, r := range it.Reasons {
		reason := attentionReason{Code: r.Code, Count: r.Count, At: r.At, Status: r.Status, DryRun: r.DryRun}
		detail := wholeWords(r.Detail, store.AttentionDetailRunes)
		if r.By != "" || detail != "" {
			reason.Untrusted = &attentionReasonText{Detail: cleanLine(detail, capValue), RequestedBy: clean(r.By, capName)}
		}
		v.Reasons = append(v.Reasons, reason)
	}
	return v
}
