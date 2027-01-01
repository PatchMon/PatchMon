package vuln

import (
	"context"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// scanFilter is what a list of scans is asked for.
type scanFilter struct {
	Host, Group    *string
	Search, Status string
	Trigger        string
	Sort, Order    string
	Limit, Offset  int
}

// scanStatusSQL is the status that readOutcome gives a scan. A scan that only cut a list is complete.
var scanStatusSQL = func() string {
	cut := `(?:` + listCutMark + ` [1-9]\d*|[1-9]\d* items had more than \d+ CVEs and list only the newest \d+)`
	other := `(?:` + strings.Join([]string{listCutMark, cutListsMark, cutMovedMark, cutRemovedMark, gapMark, keptMark, droppedMark, systemMark}, "|") + `)(?: [^;]*)?`
	return `CASE WHEN s.status = 'partial' AND 2 * s.items_unanswered <= s.items_total AND s.error ~ '^(?:` + other + `; )*` + cut + `(?:; ` + other + `)*$' THEN 'completed' ELSE s.status END`
}()

const scanOrder = "s.started_at DESC, s.id"

// scanSorts are the columns a list of scans can be sorted by.
var scanSorts = map[string]string{
	"started":  "s.started_at",
	"host":     `lower(h.friendly_name) COLLATE "C"`,
	"status":   scanStatusSQL,
	"duration": "s.finished_at - s.started_at",
	"cves":     "s.cves_found",
}

func (f scanFilter) order() string {
	by, ok := scanSorts[f.Sort]
	if !ok {
		return scanOrder
	}
	dir := "DESC"
	if f.Order == "asc" {
		dir = "ASC"
	}
	return by + " " + dir + " NULLS LAST, " + scanOrder
}

// findScans reads one page of scans, the newest first, and how many there are in all.
func findScans(ctx context.Context, d *database.DB, f scanFilter) (out []db.ListVulnScansRow, total int, err error) {
	some := ` FROM vuln_scans s JOIN hosts h ON h.id = s.host_id
		WHERE ($1::text IS NULL OR s.host_id = $1)
			AND ($2::text IS NULL OR s.host_id IN (SELECT host_id FROM host_group_memberships WHERE host_group_id = $2))
			AND ($3::text = '' OR position($3 IN lower(h.friendly_name)) > 0)
			AND ($4::text[] IS NULL OR ` + scanStatusSQL + ` = ANY($4)) AND ($5::text[] IS NULL OR s.trigger = ANY($5))`
	args := []any{f.Host, f.Group, strings.ToLower(f.Search), listOf(f.Status), listOf(f.Trigger)}
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*)::int`+some, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	var s db.ListVulnScansRow
	err = eachRow(ctx, d, `SELECT s.id, s.host_id, h.friendly_name, h.os_type, h.os_version, s.trigger, s.status, s.started_at, s.finished_at,
			s.items_total, s.items_sent, s.cache_hits, s.cves_found, s.items_unanswered, s.error`+some+` ORDER BY `+f.order()+` LIMIT $6 OFFSET $7`,
		append(args, f.Limit, f.Offset),
		[]any{&s.ID, &s.HostID, &s.Hostname, &s.OsType, &s.OsVersion, &s.Trigger, &s.Status, &s.StartedAt, &s.FinishedAt,
			&s.ItemsTotal, &s.ItemsSent, &s.CacheHits, &s.CvesFound, &s.ItemsUnanswered, &s.Error}, func() { out = append(out, s) })
	return out, total, err
}

// listOf splits a comma separated value, or returns nil for none.
func listOf(v string) []string {
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}
