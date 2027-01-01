package vuln

import (
	"net/http"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
)

const (
	installSize     = 800
	maxInstallNames = 100
)

// install is one vulnerable package on one host.
type install struct {
	HostID    string  `json:"host_id"`
	Hostname  string  `json:"hostname"`
	Name      string  `json:"name"`
	Package   string  `json:"package"`
	Source    string  `json:"source"`
	Installed string  `json:"installed_version"`
	Candidate *string `json:"candidate_version"`
	Status    string  `json:"status"`
	FixState  string  `json:"fix_state"`
	CVEs      int     `json:"cves"`
}

// listInstalls handles GET /vulnerabilities/installs: which host has which vulnerable package, for the names asked for.
func (a *api) listInstalls(w http.ResponseWriter, r *http.Request) {
	ctx, d := r.Context(), a.d.DB.DB(r.Context())
	names := r.URL.Query()["name"]
	if len(names) == 0 || len(names) > maxInstallNames || strings.Contains(strings.Join(names, ""), "\x00") {
		handler.Error(w, http.StatusBadRequest, "Name between 1 and 100 packages")
		return
	}
	const some = ` WHERE ` + packageKeySQL + ` = ANY($1::text[])`
	var rows, text int64
	err := d.RawQueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(octet_length(package_name) + octet_length(source_package) + octet_length(installed_version) + COALESCE(octet_length(candidate_version), 0)), 0)::bigint
		FROM (SELECT DISTINCT host_id, package_name, source_package, source, installed_version, candidate_version FROM host_vulnerabilities`+some+`) p`, names).Scan(&rows, &text)
	place := handler.PlaceToRead(w, r, installSize*rows+textCopies*text, err)
	if place == nil {
		return
	}
	defer place.Done()
	out := []install{}
	var i install
	var rank int
	err = eachRow(ctx, d, `SELECT v.host_id, h.friendly_name, v.name, v.package_name, v.source, v.installed_version, v.candidate_version, v.rank, v.cves
		FROM (SELECT host_id, `+packageKeySQL+` AS name, package_name, source, installed_version, MAX(candidate_version) AS candidate_version,
				MAX(`+statusRankSQL+`) AS rank, COUNT(DISTINCT cve_id)::int AS cves
			FROM host_vulnerabilities`+some+` GROUP BY 1, 2, 3, 4, 5) v
		JOIN hosts h ON h.id = v.host_id ORDER BY h.friendly_name, v.host_id, v.name, v.package_name, v.source, v.installed_version`,
		[]any{names}, []any{&i.HostID, &i.Hostname, &i.Name, &i.Package, &i.Source, &i.Installed, &i.Candidate, &rank, &i.CVEs}, func() {
			i.Status = statusByRank[rank]
			i.FixState = FixState(i.Status)
			out = append(out, i)
		})
	if err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load vulnerabilities")
		return
	}
	place.JSON(map[string]any{"items": out})
}
