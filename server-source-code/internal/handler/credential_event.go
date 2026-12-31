package handler

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	eventCredentialCreated = "api_credential_created"
	maxEventIPRanges       = 5
	maxEventIPRangeLength  = 64
)

// credentialKind names a new credential as the API integrations page does, and says what it gives access to.
func credentialKind(t db.CreateAutoEnrollmentTokenParams) (kind, access string) {
	switch store.TokenIntegrationType(t.Metadata) {
	case store.IntegrationTypeAPI:
		return "scoped API credential", scopeSummary(t.Scopes)
	case store.IntegrationTypeGetHomepage:
		return "GetHomepage credential", "dashboard statistics (read only)"
	case "proxmox-lxc":
		kind = "Proxmox LXC enrolment token"
	case "direct-host":
		kind = "direct host enrolment token"
	default:
		kind = "enrolment token"
	}
	return kind, fmt.Sprintf("enrol up to %d hosts a day", t.MaxHostsPerDay)
}

func scopeSummary(raw []byte) string {
	var scopes map[string][]string
	_ = json.Unmarshal(raw, &scopes)
	var out []string
	for _, resource := range slices.Sorted(maps.Keys(scopes)) {
		if actions := slices.Compact(slices.Sorted(slices.Values(scopes[resource]))); len(actions) > 0 {
			out = append(out, resource+": "+strings.Join(actions, ", "))
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, "; ")
}

func shortIPRanges(ranges []string) []string {
	out := []string{}
	for _, r := range ranges[:min(len(ranges), maxEventIPRanges)] {
		out = append(out, truncateForLog(cleanDeclineReason(r), maxEventIPRangeLength))
	}
	return out
}

func credentialCreatedEvent(t db.CreateAutoEnrollmentTokenParams, actor string) notifications.Event {
	name := cleanDeclineReason(t.TokenName)
	kind, access := credentialKind(t)
	expiry := "never"
	meta := map[string]interface{}{
		"credential_id":     t.ID,
		"credential_name":   name,
		"credential_kind":   kind,
		"access":            access,
		"created_by":        actor,
		"created_by_id":     stringPtrValue(t.CreatedByUserID),
		"allowed_ip_ranges": shortIPRanges(t.AllowedIpRanges),
		"allowed_ip_count":  len(t.AllowedIpRanges),
	}
	if t.ExpiresAt.Valid {
		at := t.ExpiresAt.Time.UTC()
		expiry = at.Format("2 January 2006, 15:04 UTC")
		meta["expires_at"] = at.Format(time.RFC3339)
	}
	msg := fmt.Sprintf("The %s \"%s\" was created by %s.\nAccess: %s\nExpires: %s", kind, name, actor, access, expiry)
	if n := len(t.AllowedIpRanges); n > 0 {
		msg += "\nAllowed IP addresses: " + strings.Join(shortIPRanges(t.AllowedIpRanges), ", ")
		if n > maxEventIPRanges {
			msg += fmt.Sprintf(" and %d more", n-maxEventIPRanges)
		}
	}
	return notifications.Event{
		Type:          eventCredentialCreated,
		Severity:      "warning",
		Title:         "API Credential Created - " + name,
		Message:       msg,
		ReferenceType: "api_credential",
		ReferenceID:   t.ID,
		Metadata:      meta,
	}
}
