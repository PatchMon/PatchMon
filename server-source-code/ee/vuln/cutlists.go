package vuln

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// cutList is a package for which the CVE service named more CVEs than it listed.
type cutList struct {
	Package string `json:"package"`
	// Listed is how many of them the host shows, Total how many the service knows, or 0 when it did not say.
	Listed int `json:"listed"`
	Total  int `json:"total"`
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
		parts = append(parts, fmt.Sprintf("%s=%d/%d", url.QueryEscape(l.Package), l.Listed, l.Total))
	}
	return strings.Join(parts, ",")
}

func readCutLists(s string) []cutList {
	var out []cutList
	for part := range strings.SplitSeq(s, ",") {
		name, counts, ok := strings.Cut(part, "=")
		listed, total, more := strings.Cut(counts, "/")
		pkg, err := url.QueryUnescape(name)
		if !ok || !more || err != nil {
			continue
		}
		l := cutList{Package: pkg}
		l.Listed, _ = strconv.Atoi(listed)
		l.Total, _ = strconv.Atoi(total)
		out = append(out, l)
	}
	return out
}

// countsIncomplete is whether the counts over hosts are a lower limit, because the results of one of them are.
func countsIncomplete(hosts map[string]hostAtLimit) bool {
	for _, h := range hosts {
		if h.fewer {
			return true
		}
	}
	return false
}

// cutTotals is the largest number of CVEs that the service knows for each package whose list is cut on a host.
func cutTotals(hosts map[string]hostAtLimit) map[string]int {
	out := map[string]int{}
	for _, h := range hosts {
		for _, l := range h.cut {
			out[l.Package] = max(out[l.Package], l.Total)
		}
	}
	return out
}

// markCut says which packages have counts that are a lower limit, because the service cut the list of one of their names.
func markCut(packages []*packageAgg, hosts map[string]hostAtLimit) {
	totals := cutTotals(hosts)
	for _, p := range packages {
		for _, name := range p.Binaries {
			if total, cut := totals[name]; cut {
				p.ServiceTotal, p.Incomplete = max(p.ServiceTotal, total), true
			}
		}
	}
}
