package handler

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	auditEventGroupLimitChanged = "api_credential_host_groups_changed"
	maxAllowedHostGroups        = 500
)

// WithAudit records changes of a credential's host group limit.
func (h *AutoEnrollmentHandler) WithAudit(a *store.AuditLogsStore) *AutoEnrollmentHandler {
	h.audit = a
	return h
}

// newGroupLimit checks the host groups of a new credential. nil means every host.
func (h *AutoEnrollmentHandler) newGroupLimit(w http.ResponseWriter, r *http.Request, integrationType string, sent *[]string) ([]string, bool) {
	unknown, ok := h.unknownGroups(w, r, sent)
	if !ok || sent == nil || len(*sent) == 0 {
		return nil, ok
	}
	t := db.AutoEnrollmentToken{Metadata: []byte(`{"integration_type":"` + store.IntegrationTypeAPI + `"}`)}
	if integrationType != store.IntegrationTypeAPI {
		t.Metadata = nil
	}
	if err := changeGroupLimit(&t, *sent, unknown, nil); err != nil {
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

// changeGroupLimit sets the host groups of t. A deleted group that t has already may stay. An empty list means every host.
func changeGroupLimit(t *db.AutoEnrollmentToken, sent []string, unknown map[string]bool, needs func(resource, action string) string) error {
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
	wider := before != nil && (after == nil || slices.ContainsFunc(after, func(id string) bool { return !slices.Contains(before, id) }))
	if wider {
		scopes, _ := apiscope.Parse(t.Scopes)
		for _, resource := range sortedKeys(scopes) {
			for _, a := range scopes[resource] {
				a = strings.TrimSpace(a)
				if _, active := apiscope.Find(resource, a); !active {
					continue
				}
				if missing := needs(resource, a); missing != "" {
					return settingsRefusal("To give a token with " + resource + ":" + a + " more hosts, your role needs " + missing)
				}
			}
		}
	}
	t.AllowedHostGroupIds = after
	return nil
}

func (h *AutoEnrollmentHandler) auditGroupLimit(r *http.Request, tokenID, name string, before, after []string) {
	if h.audit == nil || slices.Equal(before, after) {
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	e := newAuditEntry(r, auditEventGroupLimitChanged, actor, "", true, map[string]any{
		"credential_id": tokenID, "credential_name": name, "old": groupLimitValue(before), "new": groupLimitValue(after),
	})
	if err := h.audit.Record(context.WithoutCancel(r.Context()), e); err != nil {
		slog.Error("api credential: audit write failed", "event", e.Event, "credential_id", tokenID, "error", err)
	}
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
