package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sort"
	"strings"
)

const auditEventHostPermissionWithdrawn = "host_permission_withdrawn"

// withdrawnPermissions lists the allow_* keys that were true in before and are false in after.
func withdrawnPermissions(before, after []byte) []string {
	parse := func(b []byte) map[string]bool {
		out := map[string]bool{}
		var raw map[string]any
		if len(b) == 0 || json.Unmarshal(b, &raw) != nil {
			return out
		}
		for k, v := range raw {
			if on, ok := v.(bool); ok && strings.HasPrefix(k, "allow_") {
				out[k] = on
			}
		}
		return out
	}
	was, now := parse(before), parse(after)
	var keys []string
	for k, on := range was {
		if still, ok := now[k]; on && ok && !still {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// noteWithdrawnPermissions logs and audits a host turning off a policy.yaml permission it used to grant,
// so a host that stops CVE scanning or Docker reporting is visible.
func (h *InstallHandler) noteWithdrawnPermissions(r *http.Request, hostID, hostName string, before, after []byte) {
	if after == nil {
		return
	}
	keys := withdrawnPermissions(before, after)
	if len(keys) == 0 {
		return
	}
	name := truncateForLog(hostName, 255)
	slog.Info("host withdrew policy.yaml permissions", "host_id", hostID, "host", name, "permissions", keys)
	if h.audit == nil {
		return
	}
	entry := newAuditEntry(r, auditEventHostPermissionWithdrawn, "", "", true, map[string]any{
		"host_id": hostID, "host_name": name, "permissions": keys,
	})
	if err := h.audit.Record(r.Context(), entry); err != nil {
		slog.Warn("could not audit withdrawn host permissions", "host_id", hostID, "error", err)
	}
}
