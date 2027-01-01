package handler

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	eventCredentialCreated = "api_credential_created"
	maxEventListItems      = 5
	maxEventIPRangeLength  = 64
	maxEventGroupLength    = 100
)

func (h *AutoEnrollmentHandler) raiseCredentialCreated(ctx context.Context, p db.CreateAutoEnrollmentTokenParams) {
	t := db.AutoEnrollmentToken{
		ID: p.ID, TokenName: p.TokenName, CreatedByUserID: p.CreatedByUserID, AllowedIpRanges: p.AllowedIpRanges, MaxHostsPerDay: p.MaxHostsPerDay,
		ExpiresAt: p.ExpiresAt, Metadata: p.Metadata, Scopes: p.Scopes, AllowedHostGroupIds: p.AllowedHostGroupIds,
	}
	h.events.Raise(ctx, stringPtrValue(t.CreatedByUserID), func(ctx context.Context, actor string) notifications.Event {
		return credentialCreatedEvent(describeCredential(t, h.credentialReach(ctx, t)), actor)
	})
}

// credentialReach says which hosts an API credential reaches, or "" for other kinds, which cannot be limited to host groups.
func (h *AutoEnrollmentHandler) credentialReach(ctx context.Context, t db.AutoEnrollmentToken) string {
	if store.TokenIntegrationType(t.Metadata) != store.IntegrationTypeAPI {
		return ""
	}
	if len(t.AllowedHostGroupIds) == 0 {
		return hostReach(t.AllowedHostGroupIds, nil, nil)
	}
	names, err := h.hostGroups.Names(ctx, t.AllowedHostGroupIds)
	return hostReach(t.AllowedHostGroupIds, names, err)
}

// hostReach puts a host group limit into words. Only nil ids mean no limit, as for the API routes. names are those of the groups in ids that still exist.
func hostReach(ids, names []string, lookup error) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = `"` + truncateForLog(notifications.SafeName(name), maxEventGroupLength) + `"`
	}
	groups := shortList(quoted)
	switch missing := len(ids) - len(names); {
	case ids == nil:
		return "Reaches all hosts."
	case len(ids) == 0:
		return "Reaches no host: it is limited to host groups, and none is set."
	case lookup != nil:
		return "Limited to host groups."
	case len(names) == 0:
		return "Reaches no host: it is limited to host groups that no longer exist."
	case missing == 1:
		return "Limited to host groups: " + groups + ". 1 other group no longer exists."
	case missing > 1:
		return fmt.Sprintf("Limited to host groups: %s. %d other groups no longer exist.", groups, missing)
	}
	return "Limited to host groups: " + groups + "."
}

// credentialFacts is what an alert says about a credential, without its key or secret.
type credentialFacts struct {
	id, name, kind      string
	canPatch, canReboot bool
	lines               []string
	meta                map[string]interface{}
}

func describeCredential(t db.AutoEnrollmentToken, reach string) credentialFacts {
	f := credentialFacts{id: t.ID, name: notifications.SafeName(t.TokenName)}
	var access string
	switch store.TokenIntegrationType(t.Metadata) {
	case store.IntegrationTypeAPI:
		scopes, err := apiscope.Parse(t.Scopes)
		f.kind, access = "scoped API credential", scopeSummary(scopes)
		if err != nil {
			access = "its scopes cannot be read"
		}
		f.canPatch, f.canReboot = scopesCanPatch(scopes), scopesCanReboot(scopes)
	case store.IntegrationTypeGetHomepage:
		f.kind, access = "GetHomepage credential", "dashboard statistics (read only)"
	case "proxmox-lxc":
		f.kind = "Proxmox LXC enrolment token"
	case "direct-host":
		f.kind = "direct host enrolment token"
	default:
		f.kind = "enrolment token"
	}
	if access == "" {
		access = fmt.Sprintf("enrol up to %d hosts a day", t.MaxHostsPerDay)
	}
	addresses := widestFirst(t.AllowedIpRanges)
	f.meta = map[string]interface{}{
		"credential_id":      f.id,
		"credential_name":    f.name,
		"credential_kind":    f.kind,
		"access":             access,
		"can_start_patching": f.canPatch,
		"can_reboot_hosts":   f.canReboot,
		"allowed_ip_ranges":  addresses[:min(len(addresses), maxEventListItems)],
		"allowed_ip_count":   len(t.AllowedIpRanges),
	}
	f.lines = append(f.lines, "Access: "+access)
	if reach != "" {
		f.lines = append(f.lines, reach)
		f.meta["reach"] = reach
	}
	expiry := "never"
	if t.ExpiresAt.Valid {
		at := t.ExpiresAt.Time.UTC()
		expiry = at.Format("2 January 2006, 15:04 UTC")
		f.meta["expires_at"] = at.Format(time.RFC3339)
	}
	f.lines = append(f.lines, "Expires: "+expiry)
	if len(addresses) == 0 {
		f.lines = append(f.lines, "Allowed IP addresses: any address")
	} else {
		f.lines = append(f.lines, "Allowed IP addresses: "+shortList(addresses))
	}
	f.meta["created_by_id"] = stringPtrValue(t.CreatedByUserID)
	return f
}

func credentialCreatedEvent(f credentialFacts, actor string) notifications.Event {
	title, warning := "API Credential Created", ""
	switch {
	case f.canPatch && f.canReboot:
		title, warning = "API credential that can start patching and reboot hosts created", "This credential can start patching and reboot hosts.\n"
	case f.canPatch:
		title, warning = "API credential that can start patching created", "This credential can start patching.\n"
	case f.canReboot:
		title, warning = "API credential that can reboot hosts created", "This credential can reboot hosts.\n"
	}
	by := notifications.SafeName(actor)
	f.meta["created_by"] = by
	return notifications.Event{
		Type:          eventCredentialCreated,
		Severity:      "warning",
		Title:         title + " - " + f.name,
		Message:       warning + fmt.Sprintf("The %s \"%s\" was created.\nCreated by: %s\n", f.kind, f.name, by) + strings.Join(f.lines, "\n"),
		ReferenceType: "api_credential",
		ReferenceID:   f.id,
		Metadata:      f.meta,
	}
}

func scopeSummary(scopes map[string][]string) string {
	var out []string
	for _, resource := range sortedKeys(scopes) {
		if actions := slices.Compact(slices.Sorted(slices.Values(scopes[resource]))); len(actions) > 0 {
			out = append(out, resource+": "+strings.Join(actions, ", "))
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, "; ")
}

// widestFirst sorts the entries of an IP allow list by how much of IPv4 or IPv6 they cover, so that a short list shows the widest.
func widestFirst(entries []string) []string {
	type entry struct {
		text   string
		narrow float64
	}
	list := make([]entry, 0, len(entries))
	for _, text := range entries {
		e := entry{truncateForLog(notifications.SafeName(text), maxEventIPRangeLength), 2}
		if network, ok := middleware.AddressRange(text); ok {
			ones, bits := network.Mask.Size()
			e.narrow = float64(ones) / float64(bits)
			if ones == 0 {
				e.text += " (any address)"
			}
		}
		list = append(list, e)
	}
	slices.SortStableFunc(list, func(a, b entry) int { return cmp.Compare(a.narrow, b.narrow) })
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.text
	}
	return out
}

func shortList(items []string) string {
	s := strings.Join(items[:min(len(items), maxEventListItems)], ", ")
	if n := len(items) - maxEventListItems; n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}
