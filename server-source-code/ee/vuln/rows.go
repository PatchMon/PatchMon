package vuln

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
)

// What an answer about CVEs takes in memory while it is built, for each of what it holds. The bytes of the texts come on top.
const (
	hostStateSize   = 1500
	hostRefSize     = 250
	packageSize     = 1500
	actionSize      = 4000
	actionCVESize   = 250
	findingSize     = 2500
	hostVulnSize    = 2000
	textCopies      = 6
	inventoryCopies = 6
	// Up to here the rows themselves are the number of packages, CVEs and hosts behind the actions.
	fewVulns = 5000
	// The versions that fix a CVE, on its page.
	shownFixedVersions = 50
	// From here an action list takes the largest place, whatever its rows share.
	manyVulns = 200000
	// An inventory from a broken or hostile agent can name any number of kernel packages.
	maxKernelPackages = 5000
)

const (
	// packageKeySQL is packageKey for a row of host_vulnerabilities.
	packageKeySQL   = `CASE WHEN source IN ('package', 'kernel') AND source_package <> '' THEN source_package ELSE package_name END`
	severityRankSQL = `CASE c.severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END`
)

var (
	statusByRank   = []string{"", statusUnconfirmed, statusNoFix, statusUnknown, statusNotOffered, statusRebootRequired, statusFixable}
	severityByRank = []string{"unknown", "low", "medium", "high", "critical"}

	// statusRankSQL is the place of a status in statusByRank, and rankStatusSQL the status of v.rank.
	statusRankSQL, rankStatusSQL = func() (string, string) {
		rank, status := "CASE status", "CASE v.rank"
		for i, s := range statusByRank[1:] {
			rank += fmt.Sprintf(" WHEN '%s' THEN %d", s, i+1)
			status += fmt.Sprintf(" WHEN %d THEN '%s'", i+1, s)
		}
		return rank + " ELSE 0 END", status + " ELSE '' END"
	}()
)

func atRank(column, status string) string {
	return fmt.Sprintf("%s = %d", column, slices.Index(statusByRank, status))
}

// packageCVEsSQL has each CVE of each package once, in the best of its states.
func packageCVEsSQL(where string) string {
	return `SELECT ` + packageKeySQL + ` AS name, cve_id, bool_or(status <> 'unconfirmed') AS confirmed, MAX(` + statusRankSQL + `) AS status_rank,
			bool_or(status = 'fixable' AND source IN ('package', 'kernel')) AS patchable
			FROM host_vulnerabilities WHERE ` + where + ` GROUP BY 1, 2`
}

// cveFacts is what an action needs to know about a CVE.
type cveFacts struct {
	Severity string
	KEV      bool
}

var unknownCVE = &cveFacts{Severity: "unknown"}

// vulnGroup is one vulnerability of a package, on every host that has it in the same state.
type vulnGroup struct {
	CveID            string
	PackageName      string
	SourcePackage    string
	FixedVersion     *string
	CandidateVersion *string
	Source           string
	Status           string
	Exposed          bool
	cve              *cveFacts
}

// eachRow scans every row that query selects into dest and calls fn after each.
func eachRow(ctx context.Context, d *database.DB, query string, args []any, dest []any, fn func()) error {
	rows, err := d.Raw(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		fn()
	}
	return rows.Err()
}

// cveCount is how many CVEs of all hosts have the same state.
type cveCount struct {
	Severity, Status string
	KEV, Exposed     bool
	N                int
}

func countCVEs(ctx context.Context, d *database.DB) ([]cveCount, error) {
	var out []cveCount
	var c cveCount
	var rank int
	err := eachRow(ctx, d, `SELECT COALESCE(c.severity, 'unknown'), COALESCE(c.kev, FALSE), v.rank, v.exposed, COUNT(*)::int
		FROM (SELECT cve_id, MAX(`+statusRankSQL+`) AS rank, bool_or(exposed) AS exposed FROM host_vulnerabilities GROUP BY 1) v
		LEFT JOIN vuln_cves c ON c.id = v.cve_id GROUP BY 1, 2, 3, 4`,
		nil, []any{&c.Severity, &c.KEV, &rank, &c.Exposed, &c.N}, func() {
			c.Status = statusByRank[rank]
			out = append(out, c)
		})
	return out, err
}

// vulnPackages reads the packages with vulnerabilities, the worst first. limit is how many, or nil for all.
func vulnPackages(ctx context.Context, d *database.DB, limit *int) ([]*packageAgg, error) {
	out, by := []*packageAgg{}, map[string]*packageAgg{}
	var p packageAgg
	var rank int
	err := eachRow(ctx, d, `SELECT v.name, COUNT(*) FILTER (WHERE confirmed)::int AS cves,
			COUNT(*) FILTER (WHERE confirmed AND c.severity = 'critical')::int AS critical, COUNT(*) FILTER (WHERE confirmed AND c.severity = 'high')::int,
			COUNT(*) FILTER (WHERE confirmed AND c.severity = 'medium')::int, COUNT(*) FILTER (WHERE confirmed AND c.severity = 'low')::int,
			COUNT(*) FILTER (WHERE confirmed AND c.kev)::int AS kev, COUNT(*) FILTER (WHERE `+atRank("status_rank", statusFixable)+`)::int,
			COUNT(*) FILTER (WHERE `+atRank("status_rank", statusRebootRequired)+`)::int, COUNT(*) FILTER (WHERE `+atRank("status_rank", statusNotOffered)+`)::int,
			COUNT(*) FILTER (WHERE `+atRank("status_rank", statusUnknown)+`)::int, COUNT(*) FILTER (WHERE `+atRank("status_rank", statusNoFix)+`)::int, COUNT(*) FILTER (WHERE NOT confirmed)::int, COALESCE(MAX(`+severityRankSQL+`) FILTER (WHERE confirmed), 0),
			bool_or(patchable)
		FROM (`+packageCVEsSQL("TRUE")+`) v
		LEFT JOIN vuln_cves c ON c.id = v.cve_id GROUP BY 1 ORDER BY kev DESC, critical DESC, cves DESC, v.name COLLATE "C" LIMIT $1`,
		[]any{limit}, []any{&p.Name, &p.CVEs, &p.Critical, &p.High, &p.Medium, &p.Low, &p.KEV, &p.Fixable, &p.Reboot, &p.NotOffered, &p.FixUnknown, &p.NoFix, &p.Unconfirmed, &rank, &p.CanPatch}, func() {
			row := p
			row.MaxSeverity, row.Binaries, row.FixState = severityByRank[rank], []string{}, FixState(row.bestStatus())
			out, by[row.Name] = append(out, &row), &row
		})
	if err != nil {
		return nil, err
	}
	var names []string
	if limit != nil {
		for _, p := range out {
			names = append(names, p.Name)
		}
	}
	const some = ` WHERE ($1::text[] IS NULL OR ` + packageKeySQL + ` = ANY($1))`
	var name, text string
	var n int
	if err := eachRow(ctx, d, `SELECT name, COUNT(*)::int FROM (SELECT DISTINCT `+packageKeySQL+` AS name, host_id FROM host_vulnerabilities`+some+`) p GROUP BY 1`,
		[]any{names}, []any{&name, &n}, func() {
			if p := by[name]; p != nil {
				p.Hosts = n
			}
		}); err != nil {
		return nil, err
	}
	var g vulnGroup
	var fixed *string
	var offered bool
	err = eachRow(ctx, d, `SELECT DISTINCT `+packageKeySQL+`, package_name COLLATE "C", CASE WHEN source IN ('unmanaged', 'agent', 'agent_update') THEN source ELSE '' END,
		CASE WHEN status <> 'unconfirmed' AND fixed_version <> '' THEN fixed_version WHEN status = 'fixable' THEN candidate_version END, status = 'fixable' FROM host_vulnerabilities`+some+` ORDER BY 2`,
		[]any{names}, []any{&name, &text, &g.Source, &fixed, &offered}, func() {
			p := by[name]
			if p == nil {
				return
			}
			if n := len(p.Binaries); n == 0 || p.Binaries[n-1] != text {
				p.Binaries = append(p.Binaries, text)
			}
			if fixed == nil {
				return
			}
			newer := func(than *string) bool {
				if than == nil {
					return true
				}
				c := compareVersions(rowFamily(&g), *fixed, *than)
				return c > 0 || c == 0 && *fixed < *than
			}
			if newer(p.FixVersion) {
				p.FixVersion = fixed
			}
			if offered && newer(p.OfferedFix) {
				p.OfferedFix = fixed
			}
		})
	return out, err
}

// placeForPackages waits for memory for the list of all packages, or answers 503 and returns nil.
func (a *api) placeForPackages(w http.ResponseWriter, r *http.Request) *handler.ReadPlace {
	var packages, text int64
	err := a.d.DB.DB(r.Context()).RawQueryRow(r.Context(), `SELECT COUNT(*), COALESCE(SUM(octet_length(name) + octet_length(package_name)), 0)::bigint
		FROM (SELECT DISTINCT `+packageKeySQL+` AS name, package_name FROM host_vulnerabilities) p`).Scan(&packages, &text)
	return handler.PlaceToRead(w, r, packageSize*packages+textCopies*text, err)
}

// cveFilter is what a list of CVEs is asked for.
type cveFilter struct {
	Host             *string
	Severity, Status string
	Fixable, KEV     string
	Search           string
	Group            *string
	Package          string
	IDs              []string
	Exploit, Exposed string
	Sort, Order      string
	Limit, Offset    int
}

const cveOrder = `kev DESC, severity_rank DESC, COALESCE(cvss, 0) DESC, cve_id COLLATE "C" DESC`

// cveSorts are the columns a list of CVEs can be sorted by, and what each needs from host_vulnerabilities.
var cveSorts = map[string]struct{ by, needs string }{
	"cve":       {`cve_id COLLATE "C"`, ""},
	"severity":  {"severity_rank", ""},
	"cvss":      {"cvss", ""},
	"epss":      {"epss", ""},
	"published": {"published", ""},
	"fix":       {"rank", ""},
	"package":   {`sort_key`, `MIN(package_name COLLATE "C")`},
	"hosts":     {"sort_key", "COUNT(DISTINCT host_id)"},
}

// sorting returns the order of the list, which always ends in the id so that pages do not overlap, and the value it sorts by.
func (f cveFilter) sorting() (order, needs string) {
	s, ok := cveSorts[f.Sort]
	if !ok {
		return cveOrder, "NULL::int"
	}
	dir := "DESC"
	if f.Order == "asc" {
		dir = "ASC"
	}
	return s.by + " " + dir + " NULLS LAST, " + cveOrder, cmp.Or(s.needs, "NULL::int")
}

// findCVEs reads one page of CVEs, the worst first, without their hosts and packages, and how many there are in all.
func findCVEs(ctx context.Context, d *database.DB, f cveFilter) (out []*cveAgg, total int, err error) {
	var id *string
	var rank *int
	var c cveAgg
	var sev *string
	var kev, exploit *bool
	order, needs := f.sorting()
	err = eachRow(ctx, d, `WITH m AS MATERIALIZED (
			SELECT v.cve_id, v.rank, COALESCE(c.severity, 'unknown') AS severity, `+severityRankSQL+` AS severity_rank, COALESCE(c.kev, FALSE) AS kev,
				COALESCE(c.has_exploit, FALSE) AS has_exploit, c.cvss, c.epss, c.epss_percentile, c.published, v.sort_key
			FROM (SELECT cve_id, MAX(`+statusRankSQL+`) AS rank, bool_or(exposed) AS exposed, `+needs+` AS sort_key,
					bool_or($1::text <> '' AND (position($1 IN lower(package_name)) > 0 OR host_id IN (SELECT id FROM hosts WHERE position($1 IN lower(friendly_name)) > 0))) AS found
				FROM host_vulnerabilities WHERE ($2::text IS NULL OR host_id = $2)
					AND ($10::text IS NULL OR host_id IN (SELECT host_id FROM host_group_memberships WHERE host_group_id = $10))
					AND ($11::text = '' OR `+packageKeySQL+` = $11) AND ($12::text[] IS NULL OR cve_id = ANY($12)) GROUP BY 1) v
			LEFT JOIN vuln_cves c ON c.id = v.cve_id
			WHERE ($1 = '' OR v.found OR position($1 IN lower(v.cve_id)) > 0 OR position($1 IN lower(c.summary)) > 0)
				AND ($3::text = '' OR COALESCE(c.severity, 'unknown') = ANY(string_to_array($3, ',')))
				AND ($4::text = '' OR v.rank = ANY($5::int[]))
				AND ($6::text = '' OR (`+atRank("v.rank", statusFixable)+`) = ($6 = 'true'))
				AND ($7::text <> 'true' OR c.kev) AND ($13::text <> 'true' OR c.has_exploit) AND ($14::text <> 'true' OR v.exposed))
		SELECT t.n, p.cve_id, p.rank, p.severity, p.severity_rank, p.kev, p.has_exploit, p.cvss, p.epss, p.epss_percentile, p.published FROM (SELECT COUNT(*)::int AS n FROM m) t LEFT JOIN
			(SELECT * FROM m ORDER BY `+order+` LIMIT $8 OFFSET $9) p ON TRUE ORDER BY `+order,
		[]any{f.Search, f.Host, f.Severity, f.Status, statusRanks(f.Status), f.Fixable, f.KEV, f.Limit, f.Offset, f.Group, f.Package, f.IDs, f.Exploit, f.Exposed},
		[]any{&total, &id, &rank, &sev, new(*int), &kev, &exploit, &c.CVSS, &c.EPSS, &c.EPSSPercentile, &c.Published}, func() {
			if id == nil {
				return
			}
			row := c
			row.ID, row.Status, row.Severity, row.KEV, row.HasExploit = *id, statusByRank[*rank], *sev, *kev, *exploit
			row.FixState = FixState(row.Status)
			row.Hosts, row.Packages = []hostRef{}, []string{}
			out = append(out, &row)
		})
	return out, total, err
}

// unknownFixes counts, for each host or only for hostID, the CVEs whose best state is statusUnknown.
func unknownFixes(ctx context.Context, d *database.DB, hostID *string) (map[string]int32, error) {
	out := map[string]int32{}
	var id string
	var n int32
	err := eachRow(ctx, d, `SELECT host_id, COUNT(*)::int FROM (SELECT host_id, MAX(`+statusRankSQL+`) AS rank FROM host_vulnerabilities
			WHERE host_id IN (SELECT host_id FROM host_vulnerabilities WHERE status = 'unknown' AND ($1::text IS NULL OR host_id = $1)) GROUP BY host_id, cve_id) v
		WHERE `+atRank("rank", statusUnknown)+` GROUP BY 1`, []any{hostID}, []any{&id, &n}, func() { out[id] = n })
	return out, err
}

type heldPackage struct{ host, name string }

// heldPackages are the packages of affected that their host holds at its version.
func heldPackages(ctx context.Context, d *database.DB, affected []db.ListCveAffectedRow) (map[heldPackage]bool, error) {
	hosts, names, out := []string{}, []string{}, map[heldPackage]bool{}
	for _, x := range affected {
		if x.Status == statusNotOffered {
			hosts, names = append(hosts, x.HostID), append(names, x.PackageName)
		}
	}
	if len(hosts) == 0 {
		return out, nil
	}
	var p heldPackage
	err := eachRow(ctx, d, `SELECT i.host_id, p->>'name' FROM vuln_inventories i, jsonb_path_query(i.inventory, 'lax $.packages[*] ? (@.held == true)') p
		WHERE i.host_id = ANY($1::text[]) AND p->>'name' = ANY($2::text[])`, []any{uniq(hosts), uniq(names)}, []any{&p.host, &p.name}, func() { out[p] = true })
	return out, err
}

func statusRanks(list string) []int {
	out := []int{}
	for _, s := range strings.Split(list, ",") {
		if rank := slices.Index(statusByRank, s); rank > 0 {
			out = append(out, rank)
		}
	}
	return out
}

// placeForCVEs waits for memory for the hosts, packages and summaries of the CVEs ids, or answers 503 and returns nil.
func (a *api) placeForCVEs(w http.ResponseWriter, r *http.Request, ids []string, hostID *string) *handler.ReadPlace {
	var allHosts, hosts, packages, text int64
	err := a.d.DB.DB(r.Context()).RawQueryRow(r.Context(), `WITH hv AS (SELECT cve_id, host_id, package_name FROM host_vulnerabilities WHERE cve_id = ANY($1::text[]) AND ($2::text IS NULL OR host_id = $2))
		SELECT (SELECT COUNT(*) FROM hosts), h.n, p.n, (h.bytes + p.bytes + s.bytes)::bigint
		FROM (SELECT COUNT(*) AS n, COALESCE(SUM(octet_length(friendly_name)), 0) AS bytes FROM (SELECT DISTINCT cve_id, host_id FROM hv) x JOIN hosts ON id = host_id) h,
			(SELECT COUNT(*) AS n, COALESCE(SUM(octet_length(package_name)), 0) AS bytes FROM (SELECT DISTINCT cve_id, package_name FROM hv) x) p,
			(SELECT COALESCE(SUM(octet_length(summary)), 0) AS bytes FROM vuln_cves WHERE id = ANY($1)) s`, ids, hostID).Scan(&allHosts, &hosts, &packages, &text)
	return handler.PlaceToRead(w, r, hostRefSize*(allHosts+hosts+packages)+textCopies*text, err)
}

// fillCVEs adds the hosts, the packages, the fixed version and the summary of the CVEs that are shown.
func fillCVEs(ctx context.Context, d *database.DB, shown []*cveAgg, hostID, group *string) error {
	names, err := hostNames(ctx, d)
	if err != nil {
		return err
	}
	by, ids := map[string]*cveAgg{}, cveIDs(shown)
	for _, c := range shown {
		by[c.ID] = c
	}
	const of = ` FROM host_vulnerabilities WHERE cve_id = ANY($1::text[]) AND ($2::text IS NULL OR host_id = $2)
		AND ($3::text IS NULL OR host_id IN (SELECT host_id FROM host_group_memberships WHERE host_group_id = $3))`
	var cve, text string
	if err := eachRow(ctx, d, `SELECT DISTINCT cve_id, host_id`+of, []any{ids, hostID, group}, []any{&cve, &text}, func() {
		if h, ok := names[text]; ok {
			by[cve].Hosts = append(by[cve].Hosts, *h)
		}
	}); err != nil {
		return err
	}
	var patch bool
	if err := eachRow(ctx, d, `SELECT cve_id, package_name, bool_or(status = 'fixable' AND source IN ('package', 'kernel'))`+of+` GROUP BY 1, 2`, []any{ids, hostID, group}, []any{&cve, &text, &patch}, func() {
		by[cve].Packages = append(by[cve].Packages, text)
		by[cve].CanPatch = by[cve].CanPatch || patch
	}); err != nil {
		return err
	}
	for _, c := range shown {
		slices.SortFunc(c.Hosts, func(x, y hostRef) int {
			return cmp.Or(strings.Compare(x.Hostname, y.Hostname), strings.Compare(x.ID, y.ID))
		})
		slices.Sort(c.Packages)
		c.HostCount = len(c.Hosts)
	}
	if err := eachRow(ctx, d, `SELECT DISTINCT ON (cve_id) cve_id, fixed_version`+of+` AND fixed_version <> '' ORDER BY cve_id, package_name, source_package, fixed_version`,
		[]any{ids, hostID, group}, []any{&cve, &text}, func() {
			v := text
			by[cve].FixedIn = &v
		}); err != nil {
		return err
	}
	var summary *string
	return eachRow(ctx, d, `SELECT id, summary FROM vuln_cves WHERE id = ANY($1::text[])`, []any{ids}, []any{&cve, &summary}, func() { by[cve].Summary = summary })
}

func cveIDs(cves []*cveAgg) []string {
	ids := make([]string, 0, len(cves))
	for _, c := range cves {
		ids = append(ids, c.ID)
	}
	return ids
}

// hostNames reads the names of all hosts.
func hostNames(ctx context.Context, d *database.DB) (map[string]*hostRef, error) {
	out := map[string]*hostRef{}
	var id, name string
	err := eachRow(ctx, d, `SELECT id, friendly_name FROM hosts`, nil, []any{&id, &name}, func() { out[id] = &hostRef{ID: id, Hostname: name} })
	return out, err
}

// placeForHostStates waits for memory for a row for each host, or answers 503 and returns nil.
func (a *api) placeForHostStates(w http.ResponseWriter, r *http.Request) *handler.ReadPlace {
	var hosts int64
	err := a.d.DB.DB(r.Context()).RawQueryRow(r.Context(), `SELECT COUNT(*) FROM hosts`).Scan(&hosts)
	return handler.PlaceToRead(w, r, hostStateSize*hosts, err)
}

// placeForActions waits for memory for the actions, which hold their CVEs, packages, hosts and findings, or answers 503 and returns nil.
func (a *api) placeForActions(w http.ResponseWriter, r *http.Request) *handler.ReadPlace {
	ctx, d := r.Context(), a.d.DB.DB(r.Context())
	const texts = `octet_length(package_name) + octet_length(source_package) + COALESCE(octet_length(fixed_version), 0) + COALESCE(octet_length(candidate_version), 0)`
	var hosts, vulns, text, findings, findingText int64
	err := d.RawQueryRow(ctx, `SELECT (SELECT COUNT(*) FROM hosts), (SELECT COUNT(*) FROM host_vulnerabilities), COUNT(*), COALESCE(SUM(octet_length(title) + octet_length(detail) + octet_length(ref)), 0)::bigint
		FROM host_security_findings`).Scan(&hosts, &vulns, &findings, &findingText)
	groups, cves, refs := vulns, vulns, vulns
	switch {
	case err != nil || vulns >= manyVulns:
	case vulns <= fewVulns:
		err = d.RawQueryRow(ctx, `SELECT COALESCE(SUM(`+texts+`), 0)::bigint FROM host_vulnerabilities`).Scan(&text)
	default:
		err = d.RawQueryRow(ctx, `SELECT g.n, g.bytes, c.n, h.n
			FROM (SELECT COUNT(*) AS n, COALESCE(SUM(`+texts+`), 0)::bigint AS bytes FROM (SELECT DISTINCT source, package_name, source_package, fixed_version, candidate_version FROM host_vulnerabilities) x) g,
				(SELECT COUNT(*) AS n FROM (SELECT DISTINCT cve_id, package_name, source_package FROM host_vulnerabilities) x) c,
				(SELECT COUNT(*) AS n FROM (SELECT DISTINCT host_id, package_name, source_package FROM host_vulnerabilities) x) h`).Scan(&groups, &text, &cves, &refs)
	}
	return handler.PlaceToRead(w, r, hostStateSize*hosts+actionSize*groups+actionCVESize*cves+hostRefSize*refs+findingSize*findings+textCopies*(text+findingText), err)
}

// sumActions adds up the vulnerabilities of hosts, or of every host for nil, by what to do about them.
func (a *api) sumActions(ctx context.Context, hosts []string) (*actionSum, error) {
	d, sum := a.d.DB.DB(ctx), newActionSum()
	facts, known := map[string]*cveFacts{}, map[cveFacts]*cveFacts{}
	var id string
	var f cveFacts
	if err := eachRow(ctx, d, `SELECT c.id, COALESCE(c.severity, 'unknown'), COALESCE(c.kev, FALSE) FROM vuln_cves c WHERE EXISTS (SELECT 1 FROM host_vulnerabilities hv WHERE hv.cve_id = c.id)`,
		nil, []any{&id, &f.Severity, &f.KEV}, func() {
			if known[f] == nil {
				same := f
				known[f] = &same
			}
			facts[id] = known[f]
		}); err != nil {
		return nil, err
	}
	var g vulnGroup
	if err := eachRow(ctx, d, `SELECT cve_id, package_name, source_package, fixed_version, candidate_version, source, status, bool_or(exposed) FROM host_vulnerabilities
		WHERE $1::text[] IS NULL OR host_id = ANY($1) GROUP BY 1, 2, 3, 4, 5, 6, 7 ORDER BY 1, 2, 3, 4, 5, 6, 7`,
		[]any{hosts}, []any{&g.CveID, &g.PackageName, &g.SourcePackage, &g.FixedVersion, &g.CandidateVersion, &g.Source, &g.Status, &g.Exposed}, func() {
			if g.cve = facts[g.CveID]; g.cve == nil {
				g.cve = unknownCVE
			}
			sum.add(&g)
		}); err != nil {
		return nil, err
	}
	names, err := hostNames(ctx, d)
	if err != nil {
		return nil, err
	}
	high, low := &cveFacts{Severity: "high"}, &cveFacts{Severity: "low"}
	var serious bool
	// Only what actionSum.group looks at.
	err = eachRow(ctx, d, `SELECT DISTINCT hv.host_id, hv.source, hv.status,
		CASE WHEN hv.source_package <> '' AND hv.source IN ('package', 'kernel') OR hv.source IN ('unmanaged', 'agent_update', 'website') THEN '' ELSE hv.package_name END,
		hv.source_package, CASE WHEN hv.source = 'kernel' THEN hv.candidate_version END, hv.status IN ('no_fix', 'not_offered', 'unknown') AND COALESCE(c.severity, '') IN ('critical', 'high') FROM host_vulnerabilities hv LEFT JOIN vuln_cves c ON c.id = hv.cve_id
		WHERE $1::text[] IS NULL OR hv.host_id = ANY($1)`,
		[]any{hosts}, []any{&id, &g.Source, &g.Status, &g.PackageName, &g.SourcePackage, &g.CandidateVersion, &serious}, func() {
			if g.cve = low; serious {
				g.cve = high
			}
			if h, ok := names[id]; ok {
				sum.addHost(&g, h.ID, h.Hostname)
			}
		})
	return sum, err
}

// actionFindings reads the findings in the order of ListFindings, without their data.
func actionFindings(ctx context.Context, d *database.DB, hosts []string) ([]db.ListFindingsRow, error) {
	var out []db.ListFindingsRow
	var f db.ListFindingsRow
	err := eachRow(ctx, d, `SELECT f.host_id, h.friendly_name, f.kind, f.ref, f.severity, f.title, f.detail FROM host_security_findings f JOIN hosts h ON h.id = f.host_id
		WHERE $1::text[] IS NULL OR f.host_id = ANY($1)
		ORDER BY CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, h.friendly_name, f.kind, f.ref, f.host_id`,
		[]any{hosts}, []any{&f.HostID, &f.Hostname, &f.Kind, &f.Ref, &f.Severity, &f.Title, &f.Detail}, func() { out = append(out, f) })
	return out, err
}

const kernelAction = "upgrade_kernel:"

// setKernelPackages gives every kernel upgrade the installed kernel packages whose pending update brings in its kernel.
func setKernelPackages(ctx context.Context, d *database.DB, items []action) error {
	type upgrade struct {
		item     *action
		hosts    map[string]bool
		packages map[string]bool
	}
	upgrades, ids := map[string]*upgrade{}, map[string]bool{}
	for i := range items {
		if kernel, ok := strings.CutPrefix(items[i].ID, kernelAction); ok {
			u := &upgrade{&items[i], map[string]bool{}, map[string]bool{}}
			for _, h := range items[i].Hosts {
				u.hosts[h.ID], ids[h.ID] = true, true
			}
			upgrades[kernel] = u
		}
	}
	if len(upgrades) == 0 {
		return nil
	}
	var host, name, candidate string
	found := 0
	err := eachRow(ctx, d, `SELECT i.host_id, p->>'package', COALESCE(p->>'candidate_version', '') FROM vuln_inventories i,
			jsonb_path_query(i.inventory, 'lax $.pending_fix_cves[*] ? (@.package starts with "linux-")') p
		WHERE i.host_id = ANY($1::text[])
		UNION SELECT hp.host_id, p.name, COALESCE(hp.available_version, '') FROM host_packages hp JOIN packages p ON p.id = hp.package_id
		WHERE hp.host_id = ANY($1::text[]) AND hp.needs_update AND (p.name LIKE 'linux-%' OR p.name IN ('kernel', 'kernel-core', 'kernel-default'))`, []any{sortedKeys(ids)}, []any{&host, &name, &candidate}, func() {
		if kernelABIPackage.MatchString(name) || debKernelUserland[name] || found >= maxKernelPackages {
			return
		}
		if u := upgrades[metaKernelVersion(candidate)]; u != nil && u.hosts[host] && !u.packages[name] {
			u.packages[name] = true
			found++
		}
	})
	for _, u := range upgrades {
		u.item.Packages = sortedKeys(u.packages)
	}
	return err
}
