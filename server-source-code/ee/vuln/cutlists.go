package vuln

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// cutList is a package for which the CVE service named more CVEs than it listed.
type cutList struct {
	Package string `json:"package"`
	// Listed is how many of them the host shows, Total how many the service knows, or 0 when it did not say.
	Listed int `json:"listed"`
	Total  int `json:"total"`
	// version is what the host had of it when the service was asked, of a kernel what ran, or "" when nothing told.
	version string
	// key is the package that the lists of packages show it under.
	key string
}

const maxCutLists = 50

func countCutLists(rows []vulnRow, totals map[string]int) []cutList {
	listed := map[string]map[string]bool{}
	for _, r := range rows {
		if _, ok := totals[r.Package]; ok {
			if listed[r.Package] == nil {
				listed[r.Package] = map[string]bool{}
			}
			listed[r.Package][r.CVE] = true
		}
	}
	out := make([]cutList, 0, len(totals))
	for name, total := range totals {
		l := cutList{Package: name, Listed: len(listed[name]), Total: total}
		if l.Total <= maxVulnsPerItem {
			l.Total = 0
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b cutList) int {
		return cmp.Or(cmp.Compare(b.Total-b.Listed, a.Total-a.Listed), strings.Compare(a.Package, b.Package))
	})
	return out[:min(len(out), maxCutLists)]
}

func writeCutLists(lists []cutList) string {
	parts := make([]string, 0, len(lists))
	for _, l := range lists {
		parts = append(parts, fmt.Sprintf("%s=%d/%d@%s@%s", url.QueryEscape(l.Package), l.Listed, l.Total, url.QueryEscape(l.version), url.QueryEscape(l.key)))
	}
	return strings.Join(parts, ",")
}

func readCutLists(s string) []cutList {
	var out []cutList
	for part := range strings.SplitSeq(s, ",") {
		name, counts, ok := strings.Cut(part, "=")
		counts, version, _ := strings.Cut(counts, "@")
		version, key, _ := strings.Cut(version, "@")
		listed, total, more := strings.Cut(counts, "/")
		pkg, err := url.QueryUnescape(name)
		if !ok || !more || err != nil {
			continue
		}
		l := cutList{Package: pkg}
		l.version, _ = url.QueryUnescape(version)
		l.key, _ = url.QueryUnescape(key)
		l.Listed, _ = strconv.Atoi(listed)
		l.Total, _ = strconv.Atoi(total)
		out = append(out, l)
	}
	return out
}

// countsIncomplete is whether the counts over hosts are a lower limit, because the results of one of them are.
func countsIncomplete(hosts map[string]hostAtLimit) bool {
	for _, h := range hosts {
		if h.fewer() {
			return true
		}
	}
	return false
}

var wholeCVEID = regexp.MustCompile(`^cve-\d{4}-\d{4,}$`)

// incomplete is whether f can leave out CVEs of hosts because the service did not name them. hosts is what f's host and group let through.
func (f cveFilter) incomplete(ctx context.Context, d *database.DB, hosts map[string]hostAtLimit) (bool, error) {
	if !countsIncomplete(hosts) || wholeCVEID.MatchString(f.Search) {
		return false, nil
	}
	if f.Package == "" && len(f.IDs) == 0 {
		return true, nil
	}
	unnamed, cut := []string{}, []string{}
	for id, h := range hosts {
		if h.partly || h.cuts > len(h.cut)+len(h.moved) {
			unnamed = append(unnamed, id)
		}
		for l := range h.short() {
			if len(f.IDs) == 0 && (l.key == f.Package || l.Package == f.Package) {
				return true, nil
			}
			cut = append(cut, id+"/"+l.Package)
		}
	}
	if len(f.IDs) == 0 && len(unnamed) > 0 {
		return true, nil
	}
	var out bool
	err := d.RawQueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM host_vulnerabilities WHERE ($1::text = '' OR `+packageKeySQL+` = $1) AND ($2::text[] IS NULL OR cve_id = ANY($2))
		AND (host_id = ANY($3::text[]) OR host_id || '/' || package_name = ANY($4::text[])))`, f.Package, f.IDs, unnamed, cut).Scan(&out)
	return out, err
}

// short are the cut lists of a host and those of packages that have another version since: neither says every CVE.
func (l hostAtLimit) short() iter.Seq[cutList] {
	return func(yield func(cutList) bool) {
		for _, lists := range [][]cutList{l.cut, l.moved} {
			for _, c := range lists {
				if !yield(c) {
					return
				}
			}
		}
	}
}

// markCut says which packages have counts that are a lower limit, and how many CVEs the service knows for the version that it was asked about.
func markCut(packages []*packageAgg, hosts map[string]hostAtLimit) {
	totals, moved := map[string]int{}, map[string]bool{}
	for _, h := range hosts {
		for _, l := range h.cut {
			for _, name := range uniq([]string{l.Package, l.key}) {
				totals[name] = max(totals[name], l.Total)
			}
		}
		for _, l := range h.moved {
			moved[l.Package], moved[l.key] = true, true
		}
	}
	for _, p := range packages {
		for _, name := range uniq(append([]string{p.Name}, p.Binaries...)) {
			total, cut := totals[name]
			p.ServiceTotal, p.Moved = max(p.ServiceTotal, total), p.Moved || moved[name]
			p.Incomplete = p.Incomplete || cut || moved[name]
		}
	}
}

// movedPackage is a package whose cut list was for another version than the host has now.
type movedPackage struct {
	Package string `json:"package"`
	Kernel  bool   `json:"kernel"`
}

func movedPackages(lists []cutList) []movedPackage {
	out := make([]movedPackage, 0, len(lists))
	for _, l := range lists {
		_, image := kernelImage(l.Package)
		out = append(out, movedPackage{l.Package, image || rpmKernelPackages[l.Package]})
	}
	return out
}

// split tells the lists that are still for the version the host has from those of moved packages. Those of removed ones are left out.
func (o scanOutcome) split() (cut, moved []cutList) {
	for _, l := range o.lists {
		switch {
		case slices.Contains(o.removed, l.Package):
		case slices.Contains(o.moved, l.Package):
			moved = append(moved, l)
		default:
			cut = append(cut, l)
		}
	}
	return cut, moved
}

// askedVersion is the version of a package that the CVE service is asked about, or "" when the inventory and the report do not tell.
func (o *offers) askedVersion(name string) string {
	if _, ok := kernelImage(name); ok {
		return o.kernels.version
	}
	if rpmKernelPackages[name] {
		return o.kernels.release
	}
	if o.several[name] {
		return ""
	}
	return o.packages[name].Version
}

type listState int

const (
	listCurrent listState = iota
	listMoved
	listRemoved
)

// stateOf is what became of the package of l since the CVE service was asked about it. Another kernel that runs is a move: nobody has asked
// about it yet.
func (o *offers) stateOf(l cutList) listState {
	moved := func(now string) listState {
		if l.version == "" || now == "" || now == l.version {
			return listCurrent
		}
		return listMoved
	}
	if release, ok := kernelImage(l.Package); ok {
		if o.kernels.release != "" && o.kernels.release != release {
			return listMoved
		}
		return moved(o.kernels.version)
	}
	if rpmKernelPackages[l.Package] {
		if o.rebooted {
			return listMoved
		}
		return moved(o.kernels.release)
	}
	p, known := o.packages[l.Package]
	if o.several[l.Package] || !known && l.version == "" {
		return listCurrent
	}
	l.version = cmp.Or(l.version, p.Version)
	if o.report.newer && len(o.report.packages) > 0 {
		if rep, reported := o.report.packages[l.Package]; reported {
			return moved(rep.current)
		}
		if !known || slices.Contains([]string{"deb", "rpm", "apk", "alpm"}, purlFamily(p.PURL)) {
			return listRemoved
		}
	}
	if !known {
		return listRemoved
	}
	return moved(p.Version)
}

// noteCutLists notes on the scan behind a host's results which packages of its cut lists have another version now or are gone. The lists stay:
// a package can come back to the version that they are for.
func noteCutLists(ctx context.Context, q *db.Queries, tx pgx.Tx, hostID string, o *offers) error {
	result, err := q.GetVulnResult(ctx, db.GetVulnResultParams{HostID: hostID, NoData: noDataMark, Kept: keptMark, Dropped: droppedMark})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	lists := readOutcome(result.Status, result.Error, 0, 0).lists
	if len(lists) == 0 {
		return nil
	}
	var moved, removed []string
	for _, l := range lists {
		switch o.stateOf(l) {
		case listMoved:
			moved = append(moved, url.QueryEscape(l.Package))
		case listRemoved:
			removed = append(removed, url.QueryEscape(l.Package))
		}
	}
	notes := slices.DeleteFunc(strings.Split(*result.Error, "; "), func(n string) bool {
		mark, _, _ := strings.Cut(n, " ")
		return mark == cutMovedMark || mark == cutRemovedMark
	})
	for _, n := range []struct {
		mark  string
		names []string
	}{{cutMovedMark, moved}, {cutRemovedMark, removed}} {
		if len(n.names) > 0 {
			notes = append(notes, n.mark+" "+strings.Join(n.names, ","))
		}
	}
	if now := strings.Join(notes, "; "); now != *result.Error {
		_, err = tx.Exec(ctx, `UPDATE vuln_scans SET error = $2 WHERE id = $1`, result.ID, now)
	}
	return err
}
