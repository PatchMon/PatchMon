package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

const (
	maxMatchedPackages = 100
	minContainsLength  = 3
)

type packagesInput struct {
	HostID string `json:"host_id" jsonschema:"PatchMon host UUID from list_hosts"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset int    `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}

type updatesInput struct {
	HostID       string `json:"host_id" jsonschema:"PatchMon host UUID from list_hosts"`
	SecurityOnly bool   `json:"security_only,omitempty" jsonschema:"Only security updates"`
	Search       string `json:"search,omitempty" jsonschema:"Case-insensitive text in the package name"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset       int    `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}

type packageReported struct {
	Name      string  `json:"name"`
	Installed string  `json:"installed_version"`
	Available *string `json:"available_version"`
}

type packageView struct {
	NeedsUpdate bool            `json:"needs_update"`
	Security    bool            `json:"is_security_update" jsonschema:"Flag from the package source, not a severity"`
	LastChecked time.Time       `json:"last_checked"`
	Untrusted   packageReported `json:"untrusted"`
}

type packagesOutput struct {
	Packages []packageView `json:"packages"`
	pageInfo
	Security       int       `json:"security_updates" jsonschema:"Security updates among all matches"`
	LastReport     time.Time `json:"last_report" jsonschema:"When the host last reported"`
	ReportingState string    `json:"reporting_state" jsonschema:"stale or pending: the data is old or missing, so an empty list does not mean up to date"`
	Notice         string    `json:"untrusted_notice"`
}

type summaryInput struct {
	GroupID string `json:"group_id,omitempty" jsonschema:"Host group UUID from list_host_groups, not a name"`
}

type summaryOutput struct {
	HostsWithUpdates int64      `json:"hosts_with_updates"`
	Pending          int64      `json:"pending_updates"`
	Security         int64      `json:"security_updates"`
	Newest           *time.Time `json:"newest_package_check"`
	GroupID          string     `json:"group_id"`
	Hosts            int        `json:"total_hosts" jsonschema:"Hosts in the fleet or group"`
	Stale            int        `json:"stale_hosts" jsonschema:"Hosts without a report for two or more intervals: their data is old"`
	NeverReported    int        `json:"never_reported_hosts" jsonschema:"Hosts that never reported, so their updates are unknown"`
}

type repositoryReported struct {
	Name         string `json:"name"`
	Distribution string `json:"distribution"`
	Type         string `json:"type"`
}

type repositoryView struct {
	ID          string             `json:"id"`
	Enabled     bool               `json:"enabled"`
	Secure      bool               `json:"secure"`
	LastChecked time.Time          `json:"last_checked"`
	Untrusted   repositoryReported `json:"untrusted"`
}

type repositoriesOutput struct {
	Repositories []repositoryView `json:"repositories"`
	pageInfo
	Notice string `json:"untrusted_notice"`
}

type findInput struct {
	Name         string `json:"name" jsonschema:"Package name, such as openssl. Names differ between distributions"`
	Match        string `json:"match,omitempty" jsonschema:"exact (default, case-sensitive) or contains (at least 3 characters, any case)"`
	NeedsUpdate  *bool  `json:"needs_update,omitempty" jsonschema:"Only hosts where the package has (true) or does not have (false) a pending update"`
	SecurityOnly bool   `json:"security_only,omitempty" jsonschema:"Only hosts where the pending update is a security update"`
	GroupID      string `json:"group_id,omitempty" jsonschema:"Host group UUID from list_host_groups, not a name"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset       int    `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}

type foundText struct {
	HostName  string  `json:"host_name"`
	Hostname  *string `json:"hostname"`
	OS        string  `json:"os"`
	OSVersion string  `json:"os_version"`
	packageReported
}

type foundView struct {
	HostID         string    `json:"host_id"`
	LastReport     time.Time `json:"last_report"`
	ReportingState string    `json:"reporting_state"`
	NeedsUpdate    bool      `json:"needs_update"`
	Security       bool      `json:"is_security_update"`
	Untrusted      foundText `json:"untrusted"`
}

type findOutput struct {
	MatchingPackages int         `json:"matching_packages" jsonschema:"Package names known to PatchMon that match"`
	Installed        []foundView `json:"installed" jsonschema:"One entry for each package on each host"`
	pageInfo
	Hosts  int    `json:"total_hosts" jsonschema:"Different hosts among all matches"`
	Stale  int    `json:"stale_hosts" jsonschema:"Of those, hosts without a report for two or more intervals"`
	Note   string `json:"note,omitempty"`
	Notice string `json:"untrusted_notice"`
}

var packageTools = []tool{
	define(tool{name: "list_host_packages", title: "List installed packages", category: "packages", class: classRead, scopes: []string{HostsRead, PackagesRead},
		description: "List all packages installed on one host, by name, with their versions. Use list_host_updates for pending updates only, and find_package to look for a package on all hosts. Data is from the last agent report; no scan is started." + hostDataNote,
	}, nil, func(ctx context.Context, c *caller, _ access, in packagesInput) (packagesOutput, error) {
		return hostPackages(ctx, c, in.HostID, store.MCPPackageFilter{Limit: in.Limit, Offset: in.Offset})
	}),
	define(tool{name: "list_host_updates", title: "List pending updates", category: "packages", class: classRead, scopes: []string{HostsRead, PackagesRead},
		description: "List the pending updates of one host, security updates first. The security flag comes from the package source and is not a severity. Data is from the last agent report; no scan or installation is started." + hostDataNote,
	}, nil, func(ctx context.Context, c *caller, _ access, in updatesInput) (packagesOutput, error) {
		return hostPackages(ctx, c, in.HostID, store.MCPPackageFilter{UpdatesOnly: true, SecurityOnly: in.SecurityOnly, Search: in.Search, Limit: in.Limit, Offset: in.Offset})
	}),
	define(tool{name: "summarize_updates", title: "Summarise updates", category: "packages", class: classRead, scopes: []string{HostsRead, PackagesRead},
		description: "Count pending updates across the fleet or in one host group, and how many hosts have old or no data. Counts are host-package pairs, not different packages. No scan is started.",
	}, nil, summarizeUpdates),
	define(tool{name: "find_package", title: "Find a package", category: "packages", class: classRead, scopes: []string{HostsRead, PackagesRead},
		description: "Find the hosts that have a package, with the installed and available version on each. PatchMon compares versions with what the package source offers; this does not say whether a version is vulnerable to a CVE. Data is from the last agent reports." + hostDataNote,
	}, map[string][]string{"match": {"exact", "contains"}}, findPackage),
	define(tool{name: "list_host_repositories", title: "List repositories", category: "packages", class: classRead, scopes: []string{HostsRead, RepositoriesRead},
		description: "List reported repository names, distribution, type, enabled and security status for a host. URLs and free-text descriptions are omitted because they can contain credentials." + hostDataNote,
	}, nil, listHostRepositories),
}

func hostPackages(ctx context.Context, c *caller, hostID string, f store.MCPPackageFilter) (packagesOutput, error) {
	const failure = "unable to retrieve packages"
	var out packagesOutput
	limit, err := page(f.Limit, f.Offset)
	if err != nil {
		return out, err
	}
	f.Limit = limit
	if len(f.Search) > 200 {
		return out, errFilterTooLong
	}
	if err := c.s.knownHost(ctx, hostID); err != nil {
		return out, err
	}
	h, err := store.NewHostsStore(c.s.db).GetByID(ctx, hostID)
	if err != nil || h == nil {
		return out, errors.New(failure)
	}
	list, err := c.s.inventory().HostPackages(ctx, hostID, f)
	if err != nil {
		return out, errors.New(failure)
	}
	total, security, err := c.s.inventory().HostPackageCounts(ctx, hostID, f)
	if err != nil {
		return out, errors.New(failure)
	}
	views := make([]packageView, 0, len(list))
	for _, p := range list {
		views = append(views, packageView{NeedsUpdate: p.NeedsUpdate, Security: p.Security, LastChecked: p.LastChecked, Untrusted: reportedPackage(p)})
	}
	out.Packages, out.pageInfo = fit(views, limit, f.Offset, total)
	out.Security, out.LastReport, out.ReportingState, out.Notice = security, h.LastUpdate, c.s.clock(ctx).state(h.Status, h.LastUpdate), untrustedNotice
	return out, nil
}

func reportedPackage(p store.MCPHostPackage) packageReported {
	return packageReported{Name: clean(p.Name, capName), Installed: clean(p.Installed, capVersion), Available: cleanPtr(p.Available, capVersion)}
}

func summarizeUpdates(ctx context.Context, c *caller, _ access, in summaryInput) (summaryOutput, error) {
	const failure = "unable to retrieve update summary"
	if err := c.s.knownGroup(ctx, in.GroupID, failure); err != nil {
		return summaryOutput{}, err
	}
	sum, err := c.s.inventory().UpdateSummary(ctx, in.GroupID)
	if err != nil {
		return summaryOutput{}, errors.New(failure)
	}
	clock := c.s.clock(ctx)
	totals, err := c.s.inventory().HostTotals(ctx, store.MCPHostFilter{GroupID: in.GroupID, StaleBefore: clock.stale, OverdueBefore: clock.overdue})
	if err != nil {
		return summaryOutput{}, errors.New(failure)
	}
	return summaryOutput{HostsWithUpdates: sum.Hosts, Pending: sum.Updates, Security: sum.Security, Newest: sum.Newest, GroupID: in.GroupID,
		Hosts: totals.Total, Stale: totals.Stale, NeverReported: totals.NeverReported}, nil
}

func findPackage(ctx context.Context, c *caller, _ access, in findInput) (findOutput, error) {
	const failure = "unable to search packages"
	out := findOutput{Installed: []foundView{}, Notice: untrustedNotice}
	limit, err := page(in.Limit, in.Offset)
	if err != nil {
		return out, err
	}
	name, contains := strings.TrimSpace(in.Name), in.Match == "contains"
	switch {
	case name == "":
		return out, errors.New("name must not be empty")
	case len(name) > 200:
		return out, errFilterTooLong
	case contains && len([]rune(name)) < minContainsLength:
		return out, errors.New("match contains needs at least 3 characters")
	}
	if err := c.s.knownGroup(ctx, in.GroupID, failure); err != nil {
		return out, err
	}
	ids, err := c.s.inventory().FindPackages(ctx, name, contains, maxMatchedPackages+1)
	if err != nil {
		return out, errors.New(failure)
	}
	out.pageInfo = pageInfo{Limit: limit, Offset: in.Offset}
	switch {
	case len(ids) > maxMatchedPackages:
		return out, errors.New("more than 100 different package names contain this text; use a longer name")
	case len(ids) == 0:
		out.Note = "No host has reported a package with this name. That does not prove it is missing: names differ between distributions. Try match contains with a shorter name."
		return out, nil
	}
	clock := c.s.clock(ctx)
	f := store.MCPPackageHostFilter{PackageIDs: ids, NeedsUpdate: in.NeedsUpdate, SecurityOnly: in.SecurityOnly, GroupID: in.GroupID, StaleBefore: clock.stale, Limit: limit, Offset: in.Offset}
	list, err := c.s.inventory().PackageHosts(ctx, f)
	if err != nil {
		return out, errors.New(failure)
	}
	totals, err := c.s.inventory().PackageHostTotals(ctx, f)
	if err != nil {
		return out, errors.New(failure)
	}
	views := make([]foundView, 0, len(list))
	for _, p := range list {
		host := reportedHost(p.Host)
		views = append(views, foundView{
			HostID: p.Host.ID, LastReport: p.Host.LastUpdate, ReportingState: clock.state(p.Host.Status, p.Host.LastUpdate), NeedsUpdate: p.Package.NeedsUpdate, Security: p.Package.Security,
			Untrusted: foundText{HostName: host.Name, Hostname: host.Hostname, OS: host.OS, OSVersion: host.OSVersion, packageReported: reportedPackage(p.Package)},
		})
	}
	out.Installed, out.pageInfo = fit(views, limit, in.Offset, totals.Total)
	out.MatchingPackages, out.Hosts, out.Stale = len(ids), totals.Hosts, totals.Stale
	return out, nil
}

func listHostRepositories(ctx context.Context, c *caller, _ access, in packagesInput) (repositoriesOutput, error) {
	const failure = "unable to retrieve repositories"
	var out repositoriesOutput
	limit, err := page(in.Limit, in.Offset)
	if err != nil {
		return out, err
	}
	if err := c.s.knownHost(ctx, in.HostID); err != nil {
		return out, err
	}
	list, err := c.s.inventory().HostRepositories(ctx, in.HostID, limit, in.Offset)
	if err != nil {
		return out, errors.New(failure)
	}
	total, err := c.s.inventory().HostRepositoryCount(ctx, in.HostID)
	if err != nil {
		return out, errors.New(failure)
	}
	views := make([]repositoryView, 0, len(list))
	for _, r := range list {
		views = append(views, repositoryView{ID: r.ID, Enabled: r.Enabled, Secure: r.Secure, LastChecked: r.LastChecked,
			Untrusted: repositoryReported{Name: clean(r.Name, capName), Distribution: clean(r.Distribution, capName), Type: clean(r.Type, capOS)}})
	}
	out.Repositories, out.pageInfo = fit(views, limit, in.Offset, total)
	out.Notice = untrustedNotice
	return out, nil
}
