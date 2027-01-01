package vuln

import (
	"net/http"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
)

// scopeHosts returns the hosts that host_id and group_id of a request name, nil for every host, or answers and returns false.
func scopeHosts(w http.ResponseWriter, r *http.Request, d *database.DB) ([]string, bool) {
	host, group := r.URL.Query().Get("host_id"), r.URL.Query().Get("group_id")
	if strings.Contains(host+group, "\x00") {
		handler.Error(w, http.StatusBadRequest, "Invalid host or group")
		return nil, false
	}
	if group == "" {
		if host == "" {
			return nil, true
		}
		return []string{host}, true
	}
	out := []string{}
	var id string
	if err := eachRow(r.Context(), d, `SELECT DISTINCT host_id FROM host_group_memberships WHERE host_group_id = $1 AND ($2 = '' OR host_id = $2)`,
		[]any{group, host}, []any{&id}, func() { out = append(out, id) }); err != nil {
		handler.Error(w, http.StatusInternalServerError, "Failed to load the hosts of this group")
		return nil, false
	}
	return out, true
}

func inScope(states []db.ListVulnHostStatesRow, hosts []string) []db.ListVulnHostStatesRow {
	if hosts == nil {
		return states
	}
	want := make(map[string]bool, len(hosts))
	for _, id := range hosts {
		want[id] = true
	}
	return slices.DeleteFunc(states, func(s db.ListVulnHostStatesRow) bool { return !want[s.HostID] })
}
