package vuln

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
)

// What an answer about CVEs takes in memory while it is built.
const (
	// For each package of a CVE, or of a host behind an action, all pages but the one of a host.
	vulnRowSize = 150
	// For each host, for each host of a CVE that is shown, and for each finding behind an action, without its texts.
	hostRefSize = 250
	findingSize = 600
	// The page of a host: each vulnerability and finding, the bytes of their texts and of the inventory.
	hostVulnSize    = 2000
	hostTextCopies  = 4
	inventoryCopies = 6

	fewVulns = 20000
)

// cveFacts is what is known about a CVE, once for all hosts.
type cveFacts struct {
	Severity       string
	CVSS           *float32
	EPSS           *float32
	EPSSPercentile *float32
	KEV            bool
	HasExploit     bool
	Published      *time.Time
	summaryFound   bool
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

// loadCVEs reads the facts of every CVE that a host has. search, in lower case, marks the ones whose summary has it.
func loadCVEs(ctx context.Context, d *database.DB, search string) (map[string]*cveFacts, error) {
	out := map[string]*cveFacts{}
	var id string
	var c cveFacts
	var published pgtype.Timestamptz
	var summary *string
	err := eachRow(ctx, d, `SELECT c.id, COALESCE(c.severity, 'unknown')::text, c.cvss, c.epss, c.epss_percentile, COALESCE(c.kev, FALSE), COALESCE(c.has_exploit, FALSE), c.published,
		CASE WHEN $1::boolean THEN c.summary END FROM vuln_cves c WHERE EXISTS (SELECT 1 FROM host_vulnerabilities hv WHERE hv.cve_id = c.id)`,
		[]any{search != ""}, []any{&id, &c.Severity, &c.CVSS, &c.EPSS, &c.EPSSPercentile, &c.KEV, &c.HasExploit, &published, &summary}, func() {
			f := c
			if published.Valid {
				t := published.Time
				f.Published = &t
			}
			f.summaryFound = search != "" && summary != nil && strings.Contains(strings.ToLower(*summary), search)
			out[id] = &f
		})
	return out, err
}

// eachGroup calls fn for every vulnerability of every host, or of hostID, with equal ones as one.
func eachGroup(ctx context.Context, d *database.DB, cves map[string]*cveFacts, hostID *string, fn func(g *vulnGroup)) error {
	var g vulnGroup
	return eachRow(ctx, d, `SELECT cve_id, package_name, source_package, fixed_version, candidate_version, source, status, bool_or(exposed) FROM host_vulnerabilities
		WHERE $1::text IS NULL OR host_id = $1 GROUP BY 1, 2, 3, 4, 5, 6, 7 ORDER BY 1, 2, 3, 4, 5, 6, 7`,
		[]any{hostID}, []any{&g.CveID, &g.PackageName, &g.SourcePackage, &g.FixedVersion, &g.CandidateVersion, &g.Source, &g.Status, &g.Exposed}, func() {
			row := g
			if row.cve = cves[g.CveID]; row.cve == nil {
				row.cve = unknownCVE
			}
			fn(&row)
		})
}

// hostNames reads the names of all hosts.
func hostNames(ctx context.Context, d *database.DB) (map[string]*hostRef, error) {
	out := map[string]*hostRef{}
	var id, name string
	err := eachRow(ctx, d, `SELECT id, friendly_name FROM hosts`, nil, []any{&id, &name}, func() { out[id] = &hostRef{ID: id, Hostname: name} })
	return out, err
}

// vulnCounts is the number of hosts, of their vulnerabilities, and of the packages of all CVEs. For few vulnerabilities, that is their number.
func vulnCounts(ctx context.Context, d *database.DB) (hosts, vulns, packages int64, err error) {
	err = d.RawQueryRow(ctx, `SELECT (SELECT COUNT(*) FROM hosts), (SELECT COUNT(*) FROM host_vulnerabilities)`).Scan(&hosts, &vulns)
	if err != nil || vulns < fewVulns {
		return hosts, vulns, vulns, err
	}
	err = d.RawQueryRow(ctx, `SELECT COUNT(*) FROM (SELECT DISTINCT cve_id, package_name FROM host_vulnerabilities) p`).Scan(&packages)
	return hosts, vulns, packages, err
}

// placeForVulns waits for memory for an answer that adds up the vulnerabilities of all hosts, or answers 503 and returns nil.
func (a *api) placeForVulns(w http.ResponseWriter, r *http.Request) *handler.ReadPlace {
	hosts, _, packages, err := vulnCounts(r.Context(), a.d.DB.DB(r.Context()))
	return handler.PlaceToRead(w, r, vulnRowSize*packages+hostRefSize*hosts, err)
}

// placeForActions is placeForVulns for the actions, which hold their hosts and the findings.
func (a *api) placeForActions(w http.ResponseWriter, r *http.Request) *handler.ReadPlace {
	ctx, d := r.Context(), a.d.DB.DB(r.Context())
	var hosts, vulns, findings, text int64
	err := d.RawQueryRow(ctx, `SELECT (SELECT COUNT(*) FROM hosts), (SELECT COUNT(*) FROM host_vulnerabilities), COUNT(*), COALESCE(SUM(octet_length(title) + octet_length(detail)), 0)::bigint
		FROM host_security_findings`).Scan(&hosts, &vulns, &findings, &text)
	return handler.PlaceToRead(w, r, vulnRowSize*vulns+hostRefSize*hosts+findingSize*findings+hostTextCopies*text, err)
}

// actionFindings reads the findings in the order of ListFindings, without their data.
func actionFindings(ctx context.Context, d *database.DB) ([]db.ListFindingsRow, error) {
	var out []db.ListFindingsRow
	var f db.ListFindingsRow
	err := eachRow(ctx, d, `SELECT f.host_id, h.friendly_name, f.kind, f.ref, f.severity, f.title, f.detail FROM host_security_findings f JOIN hosts h ON h.id = f.host_id
		ORDER BY CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, h.friendly_name, f.kind, f.ref, f.host_id`,
		nil, []any{&f.HostID, &f.Hostname, &f.Kind, &f.Ref, &f.Severity, &f.Title, &f.Detail}, func() { out = append(out, f) })
	return out, err
}

// sumVulns calls add for the vulnerabilities of all hosts. byPackage asks for the number of hosts of each package as well.
func (a *api) sumVulns(ctx context.Context, add func(*vulnGroup), byPackage bool) (map[string]int, error) {
	d := a.d.DB.DB(ctx)
	cves, err := loadCVEs(ctx, d, "")
	if err != nil {
		return nil, err
	}
	if err := eachGroup(ctx, d, cves, nil, add); err != nil || !byPackage {
		return nil, err
	}
	hosts := map[string]int{}
	var name string
	var n int
	err = eachRow(ctx, d, `SELECT name, COUNT(*)::int FROM (SELECT DISTINCT `+packageKeySQL+` AS name, host_id FROM host_vulnerabilities) p GROUP BY 1`, nil, []any{&name, &n}, func() { hosts[name] = n })
	return hosts, err
}

// addActionHosts adds the hosts of every action.
func (a *api) addActionHosts(ctx context.Context, sum *actionSum) error {
	d := a.d.DB.DB(ctx)
	names, err := hostNames(ctx, d)
	if err != nil {
		return err
	}
	high, low := &cveFacts{Severity: "high"}, &cveFacts{Severity: "low"}
	var g vulnGroup
	var id string
	var serious bool
	// Only the columns that actionSum.group looks at.
	return eachRow(ctx, d, `SELECT DISTINCT hv.host_id, hv.source, hv.status, hv.package_name, hv.source_package, CASE WHEN hv.source = 'kernel' THEN hv.candidate_version END,
		COALESCE(c.severity, '') IN ('critical', 'high') FROM host_vulnerabilities hv LEFT JOIN vuln_cves c ON c.id = hv.cve_id`,
		nil, []any{&id, &g.Source, &g.Status, &g.PackageName, &g.SourcePackage, &g.CandidateVersion, &serious}, func() {
			if g.cve = low; serious {
				g.cve = high
			}
			if h, ok := names[id]; ok {
				sum.addHost(&g, h.ID, h.Hostname)
			}
		})
}

// cvesOfHostsNamed returns the CVEs of the hosts whose name has search, which is in lower case.
func cvesOfHostsNamed(ctx context.Context, d *database.DB, search string, hostID *string) (map[string]bool, error) {
	names, err := hostNames(ctx, d)
	if err != nil {
		return nil, err
	}
	var ids []string
	for id, h := range names {
		if (hostID == nil || *hostID == id) && strings.Contains(strings.ToLower(h.Hostname), search) {
			ids = append(ids, id)
		}
	}
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	var cve string
	err = eachRow(ctx, d, `SELECT DISTINCT cve_id FROM host_vulnerabilities WHERE host_id = ANY($1::text[])`, []any{ids}, []any{&cve}, func() { out[cve] = true })
	return out, err
}

// fillCVEs adds the hosts and the summary of the CVEs that are shown.
func fillCVEs(ctx context.Context, d *database.DB, shown []*cveAgg, hostID *string) error {
	names, err := hostNames(ctx, d)
	if err != nil {
		return err
	}
	by, ids := map[string]*cveAgg{}, make([]string, 0, len(shown))
	for _, c := range shown {
		by[c.ID], ids = c, append(ids, c.ID)
	}
	var cve, host string
	if err := eachRow(ctx, d, `SELECT DISTINCT cve_id, host_id FROM host_vulnerabilities WHERE cve_id = ANY($1::text[]) AND ($2::text IS NULL OR host_id = $2)`,
		[]any{ids, hostID}, []any{&cve, &host}, func() {
			if h, ok := names[host]; ok {
				by[cve].Hosts = append(by[cve].Hosts, *h)
			}
		}); err != nil {
		return err
	}
	for _, c := range shown {
		slices.SortFunc(c.Hosts, func(x, y hostRef) int {
			return cmp.Or(strings.Compare(x.Hostname, y.Hostname), strings.Compare(x.ID, y.ID))
		})
		c.HostCount = len(c.Hosts)
	}
	var summary *string
	return eachRow(ctx, d, `SELECT id, summary FROM vuln_cves WHERE id = ANY($1::text[])`, []any{ids}, []any{&cve, &summary}, func() { by[cve].Summary = summary })
}
