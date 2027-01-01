package handler

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	auditEventCredentialCreated = "api_credential_created"
	auditEventCredentialChanged = "api_credential_changed"
	auditEventCredentialDeleted = "api_credential_deleted"
	maxAllowedHostGroups        = 500
)

// WithAudit records who creates, changes and deletes credentials.
func (h *AutoEnrollmentHandler) WithAudit(a *store.AuditLogsStore) *AutoEnrollmentHandler {
	h.audit = a
	return h
}

const chooseHosts = "Say which hosts the credential reaches: send allowed_host_group_ids with at least one host group, or all_hosts: true"

// groupChoiceProblem says what is wrong with the hosts that were chosen for an API credential. No choice is no problem here.
func groupChoiceProblem(sent *[]string, allHosts bool) error {
	switch {
	case sent != nil && allHosts:
		return &scopeError{"Send allowed_host_group_ids or all_hosts: true, not both"}
	case sent != nil && len(*sent) == 0:
		return &scopeError{chooseHosts}
	}
	return nil
}

// withoutEmptyList drops the empty list that a credential for every host is read with, so that it can be sent back.
func withoutEmptyList(sent *[]string, allHosts bool) *[]string {
	if allHosts && sent != nil && len(*sent) == 0 {
		return nil
	}
	return sent
}

// newGroupLimit checks the host groups of a new credential. nil means every host.
func (h *AutoEnrollmentHandler) newGroupLimit(w http.ResponseWriter, r *http.Request, integrationType string, sent *[]string, allHosts bool) ([]string, bool) {
	if integrationType == store.IntegrationTypeAPI {
		err := groupChoiceProblem(sent, allHosts)
		if err == nil && sent == nil && !allHosts {
			err = &scopeError{chooseHosts}
		}
		if err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return nil, false
		}
	}
	unknown, ok := h.unknownGroups(w, r, sent)
	if !ok || sent == nil || len(*sent) == 0 {
		return nil, ok
	}
	t := db.AutoEnrollmentToken{Metadata: []byte(`{"integration_type":"` + store.IntegrationTypeAPI + `"}`)}
	if integrationType != store.IntegrationTypeAPI {
		t.Metadata = nil
	}
	if err := changeGroupLimit(&t, *sent, unknown); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return t.AllowedHostGroupIds, true
}

// unknownGroups returns which of the groups sent do not exist. It is read before a token is locked.
func (h *AutoEnrollmentHandler) unknownGroups(w http.ResponseWriter, r *http.Request, sent *[]string) (map[string]bool, bool) {
	if sent == nil || len(*sent) == 0 {
		return nil, true
	}
	if len(*sent) > maxAllowedHostGroups {
		Error(w, http.StatusBadRequest, "A credential can be limited to 500 host groups at most")
		return nil, false
	}
	known, err := h.hostGroups.Existing(r.Context(), *sent)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to check the host groups")
		return nil, false
	}
	unknown := map[string]bool{}
	for _, id := range *sent {
		if !slices.Contains(known, id) {
			unknown[id] = true
		}
	}
	return unknown, true
}

// changeGroupLimit sets the host groups of t. A deleted group that t has already may stay. For a token
// that is not an API credential an empty list changes nothing.
func changeGroupLimit(t *db.AutoEnrollmentToken, sent []string, unknown map[string]bool) error {
	before := t.AllowedHostGroupIds
	var after []string
	for _, id := range sent {
		if unknown[id] && !slices.Contains(before, id) {
			return invalidSetting{&scopeError{"Host group not found"}}
		}
		if !slices.Contains(after, id) {
			after = append(after, id)
		}
	}
	if len(after) > 0 && store.TokenIntegrationType(t.Metadata) != store.IntegrationTypeAPI {
		return invalidSetting{&scopeError{"Only an API credential can be limited to host groups"}}
	}
	t.AllowedHostGroupIds = after
	return nil
}

// widerRefusal refuses an edit that lets a credential do more than before, unless the caller's role covers every scope it has.
func widerRefusal(before, after db.AutoEnrollmentToken, needs func(resource, action string) string) error {
	var how string
	switch {
	case after.IsActive && !before.IsActive:
		how = "To enable"
	case before.ExpiresAt.Valid && (!after.ExpiresAt.Valid || after.ExpiresAt.Time.After(before.ExpiresAt.Time)):
		how = "To extend the expiry of"
	case widerAddresses(before.AllowedIpRanges, after.AllowedIpRanges):
		how = "To allow more addresses for"
	case before.AllowedHostGroupIds != nil && (after.AllowedHostGroupIds == nil ||
		slices.ContainsFunc(after.AllowedHostGroupIds, func(id string) bool { return !slices.Contains(before.AllowedHostGroupIds, id) })):
		how = "To give more hosts to"
	default:
		return nil
	}
	scopes, _ := apiscope.Parse(after.Scopes)
	for _, resource := range sortedKeys(scopes) {
		for _, a := range scopes[resource] {
			a = strings.TrimSpace(a)
			if _, active := apiscope.Find(resource, a); !active {
				continue
			}
			if missing := needs(resource, a); missing != "" {
				return settingsRefusal(how + " a token with " + resource + ":" + a + ", your role needs the permission " + missing)
			}
		}
	}
	return nil
}

// widerAddresses reports whether after allows an address that before does not.
func widerAddresses(before, after []string) bool {
	if len(before) == 0 {
		return false
	}
	return len(after) == 0 || slices.ContainsFunc(after, func(entry string) bool {
		to, ok := middleware.AddressRange(entry)
		return ok && !slices.ContainsFunc(before, func(entry string) bool {
			from, ok := middleware.AddressRange(entry)
			if !ok || !from.Contains(to.IP) {
				return false
			}
			was, _ := from.Mask.Size()
			is, _ := to.Mask.Size()
			return was <= is
		})
	})
}

// addressList leaves blank entries out of an IP allow list and refuses one that the sign-in check cannot read. A list of blanks is
// refused too, because an empty list allows every address.
func addressList(sent []string) ([]string, error) {
	out := []string{}
	for _, entry := range sent {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		if _, ok := middleware.AddressRange(entry); !ok {
			return nil, &scopeError{"Not an IP address or a range such as 192.0.2.0/24: " + truncateUTF8(entry, 64)}
		}
		out = append(out, entry)
	}
	if len(sent) > 0 && len(out) == 0 {
		return nil, &scopeError{"The list of allowed IP addresses has only blank entries"}
	}
	return out, nil
}

// auditCredential records what a create, an edit or a delete changed. It never records a secret.
func (h *AutoEnrollmentHandler) auditCredential(r *http.Request, event string, before, after db.AutoEnrollmentToken) {
	if h.audit == nil {
		return
	}
	shown := after
	if shown.ID == "" {
		shown = before
	}
	was, is := auditedFields(before), auditedFields(after)
	changes := map[string]any{}
	for field, v := range is {
		if old := was[field]; !reflect.DeepEqual(old, v) {
			changes[field] = map[string]any{"old": old, "new": v}
		}
	}
	if len(changes) == 0 {
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	e := newAuditEntry(r, event, actor, "", true, map[string]any{"credential_id": shown.ID, "credential_name": shown.TokenName,
		"credential_type": store.TokenIntegrationType(shown.Metadata), "changes": changes})
	if err := h.audit.Record(context.WithoutCancel(r.Context()), e); err != nil {
		slog.Error("api credential: audit write failed", "event", e.Event, "credential_id", shown.ID, "error", err)
	}
}

func auditedFields(t db.AutoEnrollmentToken) map[string]any {
	if t.ID == "" {
		return map[string]any{"name": nil, "active": nil, "allowed_ip_ranges": nil, "max_hosts_per_day": nil, "default_host_group_id": nil, "expires_at": nil, "scopes": nil, "allowed_host_group_ids": nil}
	}
	var expires, group any
	if t.ExpiresAt.Valid {
		expires = t.ExpiresAt.Time.UTC().Format(time.RFC3339)
	}
	if t.DefaultHostGroupID != nil {
		group = *t.DefaultHostGroupID
	}
	scopes, _ := apiscope.Parse(t.Scopes)
	return map[string]any{"name": t.TokenName, "active": t.IsActive, "allowed_ip_ranges": strings.Join(t.AllowedIpRanges, ", "), "max_hosts_per_day": t.MaxHostsPerDay, "default_host_group_id": group,
		"expires_at": expires, "scopes": scopes, "allowed_host_group_ids": groupLimitValue(t.AllowedHostGroupIds)}
}

func groupLimitValue(ids []string) any {
	if len(ids) == 0 {
		return "all hosts"
	}
	return ids
}

func (h *AutoEnrollmentHandler) scopeModules(r *http.Request) func(module string, writes bool) string {
	reasons := map[bool]map[string]string{true: {}, false: {}}
	for _, res := range apiscope.Resources() {
		if res.Module != "" {
			for writes := range reasons {
				reasons[writes][res.Module] = h.moduleReason(r.Context(), res.Module, writes)
			}
		}
	}
	return func(module string, writes bool) string { return reasons[writes][module] }
}
