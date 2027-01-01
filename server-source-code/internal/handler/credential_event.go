package handler

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/netip"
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

// placeForAlert takes the place of a new credential's alert before the credential is saved, or refuses the request and returns nil.
func (h *AutoEnrollmentHandler) placeForAlert(w http.ResponseWriter, r *http.Request) *credentialAlert {
	raise, release, ok := h.events.Reserve(r.Context())
	if !ok {
		w.Header().Set("Retry-After", "5")
		Error(w, http.StatusTooManyRequests, "Too many credentials are being created at once. This one was not created. Try again in a few seconds")
		return nil
	}
	return &credentialAlert{h: h, raise: raise, release: release}
}

type credentialAlert struct {
	h       *AutoEnrollmentHandler
	raise   func(ctx context.Context, actorID string, build func(ctx context.Context, actor string) notifications.Event)
	release func()
}

func (a *credentialAlert) created(ctx context.Context, p db.CreateAutoEnrollmentTokenParams) {
	t := db.AutoEnrollmentToken{
		ID: p.ID, TokenName: p.TokenName, CreatedByUserID: p.CreatedByUserID, AllowedIpRanges: p.AllowedIpRanges, MaxHostsPerDay: p.MaxHostsPerDay,
		ExpiresAt: p.ExpiresAt, Metadata: p.Metadata, Scopes: p.Scopes, AllowedHostGroupIds: p.AllowedHostGroupIds,
	}
	a.raise(ctx, stringPtrValue(t.CreatedByUserID), func(ctx context.Context, actor string) notifications.Event {
		return credentialCreatedEvent(describeCredential(t, a.h.credentialReach(ctx, t), orgTimezone(ctx, a.h.settings, a.h.cfg, a.h.log)), actor)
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

// describeCredential gives times in zone, an IANA name.
func describeCredential(t db.AutoEnrollmentToken, reach, zone string) credentialFacts {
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
	addresses := addressWords(t.AllowedIpRanges)
	f.meta = map[string]interface{}{
		"credential_id":      f.id,
		"credential_name":    f.name,
		"credential_kind":    f.kind,
		"access":             access,
		"can_start_patching": f.canPatch,
		"can_reboot_hosts":   f.canReboot,
		"allowed_ip_ranges":  append([]string{}, addresses[:min(len(addresses), maxEventListItems)]...),
	}
	f.lines = append(f.lines, "Access: "+access)
	if reach != "" {
		f.lines = append(f.lines, reach)
		f.meta["reach"] = reach
	}
	expiry := "never"
	if t.ExpiresAt.Valid {
		at, zone := timeInZone(t.ExpiresAt.Time, zone)
		expiry = at.Format("2 January 2006, 15:04 ") + zoneLabel(zone)
		f.meta["expires_at"] = at.Format(time.RFC3339)
		f.meta["expires_at_timezone"] = zone
	}
	f.lines = append(f.lines, "Expires: "+expiry)
	if len(addresses) == 0 {
		f.lines = append(f.lines, "Allowed IP addresses: any address")
	} else {
		f.lines = append(f.lines, "Allowed IP addresses: "+shortList(addresses))
		f.meta["allowed_ip_count"] = len(t.AllowedIpRanges)
	}
	f.meta["created_by_id"] = stringPtrValue(t.CreatedByUserID)
	return f
}

// timeInZone uses UTC when zone cannot be loaded, and for a time that has no four-digit year in zone.
func timeInZone(at time.Time, zone string) (time.Time, string) {
	if loc, err := time.LoadLocation(zone); err == nil {
		if local := at.In(loc); local.Year() >= 1 && local.Year() <= 9999 {
			return local, zone
		}
	}
	return at.UTC(), "UTC"
}

// zoneLabel names a zone as zoneLabel in plannedTime.js does.
func zoneLabel(zone string) string {
	switch {
	case slices.Contains([]string{"", "UTC", "Etc/UTC", "GMT", "Etc/GMT"}, zone):
		return "UTC"
	case !strings.Contains(zone, "/") || strings.HasPrefix(zone, "Etc/"):
		return zone
	}
	return strings.ReplaceAll(zone[strings.LastIndex(zone, "/")+1:], "_", " ") + " time"
}

func credentialCreatedEvent(f credentialFacts, actor string) notifications.Event {
	title, warning := "API credential created", ""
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

// addressWords puts an IP allow list into words: a family that is allowed completely first, then the ranges of both families in
// turn, each family's widest first, so that neither hides the other in a short list.
func addressWords(entries []string) []string {
	var v4, v6 []netip.Prefix
	var out, unknown []string
	for _, text := range entries {
		network, ok := middleware.AddressRange(text)
		if !ok {
			unknown = append(unknown, truncateForLog(notifications.SafeName(text), maxEventIPRangeLength))
			continue
		}
		ones, _ := network.Mask.Size()
		addr, _ := netip.AddrFromSlice(network.IP)
		if prefix := netip.PrefixFrom(addr, ones); addr.Is4() {
			v4 = append(v4, prefix)
		} else {
			v6 = append(v6, prefix)
		}
	}
	if coversAll(v4) {
		out, v4 = append(out, "any IPv4 address"), nil
	}
	if coversAll(v6) {
		out, v6 = append(out, "any IPv6 address"), nil
	}
	v4, v6 = widestFirst(v4), widestFirst(v6)
	for i := range max(len(v4), len(v6)) {
		for _, family := range [][]netip.Prefix{v4, v6} {
			switch {
			case i >= len(family):
			case family[i].IsSingleIP():
				out = append(out, family[i].Addr().String())
			default:
				out = append(out, family[i].String())
			}
		}
	}
	return append(out, unknown...)
}

func widestFirst(ranges []netip.Prefix) []netip.Prefix {
	slices.SortFunc(ranges, func(a, b netip.Prefix) int { return cmp.Or(a.Bits()-b.Bits(), a.Addr().Compare(b.Addr())) })
	return slices.Compact(ranges)
}

// coversAll reports whether ranges, all of one family, leave out no address.
func coversAll(ranges []netip.Prefix) bool {
	if len(ranges) == 0 {
		return false
	}
	sorted := slices.SortedFunc(slices.Values(ranges), func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
	next := netip.IPv6Unspecified()
	if sorted[0].Addr().Is4() {
		next = netip.IPv4Unspecified()
	}
	for _, r := range sorted {
		if r.Addr().Compare(next) > 0 {
			return false
		}
		if last := lastAddress(r); last.Compare(next) >= 0 {
			if next = last.Next(); !next.IsValid() {
				return true
			}
		}
	}
	return false
}

func lastAddress(r netip.Prefix) netip.Addr {
	b := r.Addr().AsSlice()
	for bit := r.Bits(); bit < len(b)*8; bit++ {
		b[bit/8] |= 1 << (7 - bit%8)
	}
	last, _ := netip.AddrFromSlice(b)
	return last
}

func shortList(items []string) string {
	s := strings.Join(items[:min(len(items), maxEventListItems)], ", ")
	if n := len(items) - maxEventListItems; n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}
