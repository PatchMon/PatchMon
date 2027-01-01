package vuln

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

var releaseNumber = regexp.MustCompile(`\d+(?:\.\d+)*`)

// systemOf names the system and release whose advisories the CVE service looks up for an inventory, as it reads them from the package URLs.
// An update within a release keeps the name.
func systemOf(inv *Inventory) string {
	kind, system, distro := "", inv.OS.ID, inv.OS.VersionID
	for _, p := range inv.Packages {
		rest, ok := strings.CutPrefix(p.PURL, "pkg:")
		if !ok {
			continue
		}
		path, query, _ := strings.Cut(rest, "?")
		parts := strings.Split(path, "/")
		if len(parts) < 3 || !slices.Contains([]string{"deb", "rpm", "apk", "alpm"}, parts[0]) {
			continue
		}
		kind, system = parts[0], parts[1]
		if q, err := url.ParseQuery(query); err == nil && q.Get("distro") != "" {
			distro = q.Get("distro")
		}
		break
	}
	name := strings.ToLower(system + ":" + releaseOf(kind, strings.ToLower(system), strings.ToLower(distro)))
	return strings.NewReplacer(";", "_", " ", "_").Replace(name)
}

func releaseOf(kind, system, distro string) string {
	number := releaseNumber.FindString(distro)
	parts := strings.Split(number, ".")
	minor := strings.Join(parts[:min(len(parts), 2)], ".")
	switch {
	case kind == "alpm":
		return ""
	case kind == "deb" && number == "":
		return distro
	case kind == "deb" && system == "ubuntu", kind == "apk":
		return minor
	case strings.Contains(system, "suse"):
		if len(parts) < 2 {
			return ""
		}
		return minor
	}
	return parts[0]
}

// settle follows a scan that may have brought no result: the CVEs of another system go, and the last known risk of the host stays in the trend.
func settle(ctx context.Context, d *database.DB, hostID string) error {
	earlier := func() (bool, error) {
		flags, err := scanFlags(ctx, d.Queries, &hostID)
		return err == nil && len(flags) > 0 && flags[0].Earlier, err
	}
	if left, err := earlier(); err != nil || !left {
		return err
	}
	if err := dropOtherSystem(ctx, d, hostID); err != nil {
		return err
	}
	if left, err := earlier(); err != nil || !left {
		return err
	}
	return d.Queries.CarryVulnRisk(ctx, hostID)
}

var errInventoryUnreadable = errors.New("the stored inventory cannot be read")

func storedSystem(ctx context.Context, q *db.Queries, hostID string) (string, error) {
	stored, err := q.GetVulnInventory(ctx, hostID)
	if err != nil {
		return "", err
	}
	inv, err := unmarshalInventory(stored.Inventory)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errInventoryUnreadable, err)
	}
	return systemOf(inv), nil
}

// nameResultSystem notes the system of the stored inventory on results from an older version. It runs before a new inventory replaces it.
func nameResultSystem(ctx context.Context, q *db.Queries, hostID string) error {
	if lacks, err := q.VulnResultLacksSystem(ctx, hostID); err != nil || !lacks {
		return err
	}
	system, err := storedSystem(ctx, q, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.NameVulnResultSystem(ctx, db.NameVulnResultSystemParams{HostID: hostID, System: system})
}

func dropOtherSystem(ctx context.Context, d *database.DB, hostID string) error {
	other := func(q *db.Queries) (bool, error) {
		system, err := storedSystem(ctx, q, hostID)
		if errors.Is(err, errInventoryUnreadable) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return q.HasVulnResultsOfOtherSystem(ctx, db.HasVulnResultsOfOtherSystemParams{HostID: hostID, NoData: noDataMark, Kept: keptMark, Dropped: droppedMark, System: system})
	}
	if old, err := other(d.Queries); err != nil || !old {
		return err
	}
	tx, err := d.BeginLong(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := q.LockVulnHost(ctx, hostID); err != nil {
		return err
	}
	if old, err := other(q); err != nil || !old {
		return err
	}
	if err := q.DropHostVulnerabilities(ctx, hostID); err != nil {
		return err
	}
	if err := q.DropCveFindings(ctx, hostID); err != nil {
		return err
	}
	if err := q.ClearVulnHostState(ctx, hostID); err != nil {
		return err
	}
	if err := q.MarkVulnResultsDropped(ctx, db.MarkVulnResultsDroppedParams{HostID: hostID, Dropped: droppedMark}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func scanFlags(ctx context.Context, q *db.Queries, hostID *string) ([]db.ListVulnHostScanFlagsRow, error) {
	if normal := clientscope.Normal(ctx); clientscope.IsClient(ctx) && normal != nil {
		q = normal.Queries
	}
	return q.ListVulnHostScanFlags(ctx, db.ListVulnHostScanFlagsParams{HostID: hostID, NoData: noDataMark, Kept: keptMark, Dropped: droppedMark, LimitMark: limitMark})
}

// earlierResults is the date of the results of each host whose last scan left them as they were.
func earlierResults(ctx context.Context, q *db.Queries) (map[string]time.Time, error) {
	flags, err := scanFlags(ctx, q, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for _, f := range flags {
		if f.Earlier {
			out[f.HostID] = f.MatchedAt.Time.UTC()
		}
	}
	return out, nil
}

// earlierMark says on how many of its hosts a row comes from an earlier scan, and the date of the oldest.
type earlierMark struct {
	EarlierHosts int        `json:"hosts_from_earlier_scan"`
	ResultsFrom  *time.Time `json:"results_from"`
}

func (m *earlierMark) note(hostID string, earlier map[string]time.Time) *time.Time {
	at, ok := earlier[hostID]
	if !ok {
		return nil
	}
	m.EarlierHosts++
	if m.ResultsFrom == nil || at.Before(*m.ResultsFrom) {
		m.ResultsFrom = &at
	}
	return &at
}

func (m *earlierMark) noteAll(hosts []hostRef, earlier map[string]time.Time) {
	for i := range hosts {
		hosts[i].ResultsFrom = m.note(hosts[i].ID, earlier)
	}
}

func markPackages(ctx context.Context, d *database.DB, packages []*packageAgg, earlier map[string]time.Time) error {
	if len(earlier) == 0 {
		return nil
	}
	by, ids := map[string]*packageAgg{}, make([]string, 0, len(earlier))
	for _, p := range packages {
		by[p.Name] = p
	}
	for id := range earlier {
		ids = append(ids, id)
	}
	var name, id string
	return eachRow(ctx, d, `SELECT DISTINCT `+packageKeySQL+`, host_id FROM host_vulnerabilities WHERE host_id = ANY($1::text[])`, []any{ids}, []any{&name, &id}, func() {
		if p := by[name]; p != nil {
			p.note(id, earlier)
		}
	})
}
