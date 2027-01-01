package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
)

// ModuleReason says why the request's context cannot use a licence module, for reading or for writing, or "".
type ModuleReason func(ctx context.Context, module string, writes bool) string

// WithModules tells the handler which licence modules a scope can be given for.
func (h *AutoEnrollmentHandler) WithModules(m ModuleReason) *AutoEnrollmentHandler {
	h.modules = m
	return h
}

func (h *AutoEnrollmentHandler) moduleReason(ctx context.Context, module string, writes bool) string {
	if module == "" {
		return ""
	}
	if h.modules == nil {
		return "This server does not have this module"
	}
	return h.modules(ctx, module, writes)
}

type scopeActionItem struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Available   bool   `json:"available"`
	Grantable   bool   `json:"grantable"`
	Reason      string `json:"reason"`
	// WorksWithGroupLimit is false for an action that refuses every credential limited to host groups.
	WorksWithGroupLimit bool `json:"works_with_group_limit"`
}

type scopeResourceItem struct {
	Key         string            `json:"key"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Available   bool              `json:"available"`
	Reason      string            `json:"reason"`
	Actions     []scopeActionItem `json:"actions"`
}

// Scopes handles GET /auto-enrollment/scopes
func (h *AutoEnrollmentHandler) Scopes(w http.ResponseWriter, r *http.Request) {
	holds := h.holds(r)
	out := []scopeResourceItem{}
	for _, res := range apiscope.Resources() {
		item := scopeResourceItem{Key: res.Key, Label: res.Label, Description: res.Description, Actions: []scopeActionItem{}}
		for _, a := range res.Actions {
			reason := a.Unavailable
			if reason == "" {
				reason = h.moduleReason(r.Context(), res.Module, a.Writes)
			}
			action := scopeActionItem{Key: a.Key, Label: a.Label, Description: a.Description, Available: reason == "", Reason: reason, WorksWithGroupLimit: a.Limit != apiscope.LimitRefuse}
			if action.Available {
				item.Available = true
				if missing := scopeNeeds(holds, a); missing != "" {
					action.Reason = "Your role needs the permission " + missing
				}
				action.Grantable = action.Reason == ""
			}
			item.Actions = append(item.Actions, action)
		}
		if !item.Available {
			item.Reason = item.Actions[0].Reason
		}
		out = append(out, item)
	}
	JSON(w, http.StatusOK, map[string]any{"resources": out})
}

// holds reads the caller's permissions once each.
func (h *AutoEnrollmentHandler) holds(r *http.Request) func(permission string) bool {
	known := map[string]bool{}
	return func(permission string) bool {
		held, ok := known[permission]
		if !ok {
			held = roleHasPermission(r, h.perms, permission)
			known[permission] = held
		}
		return held
	}
}

func scopeNeeds(holds func(string) bool, a apiscope.Action) string {
	if slices.ContainsFunc(a.Permissions, func(p string) bool { return !holds(p) }) {
		return apiscope.PermissionNames(a.Permissions...)
	}
	return ""
}

// scopeGiver reads the caller's permissions now, so that nothing else is read while a token is locked. The function it returns
// says what the caller's role needs to give an action, or "".
func (h *AutoEnrollmentHandler) scopeGiver(r *http.Request) func(resource, action string) string {
	holds := h.holds(r)
	missing := map[string]string{}
	for _, res := range apiscope.Resources() {
		for _, a := range res.Actions {
			missing[res.Key+":"+a.Key] = scopeNeeds(holds, a)
		}
	}
	return func(resource, action string) string {
		if m, known := missing[resource+":"+action]; known {
			return m
		}
		return "a permission that does not exist"
	}
}

// scopeRefusal says why the caller may not give a token an action that before does not have, or "".
func scopeRefusal(needs func(resource, action string) string, before, after map[string][]string) string {
	for _, resource := range sortedKeys(after) {
		for _, action := range after[resource] {
			if apiscope.Has(before, resource, action) {
				continue
			}
			if missing := needs(resource, action); missing != "" {
				return "To give a token " + resource + ":" + action + ", your role needs the permission " + missing
			}
		}
	}
	return ""
}

func sortedKeys(scopes map[string][]string) []string {
	keys := make([]string, 0, len(scopes))
	for k := range scopes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// readScopes trims the actions, and refuses a name that the token does not have yet and that is not known or not available.
func readScopes(stored map[string][]string, raw json.RawMessage, moduleReason func(module string, writes bool) string) (map[string][]string, error) {
	var sent map[string]interface{}
	if err := json.Unmarshal(raw, &sent); err != nil {
		return nil, &scopeError{"Scopes must be an object"}
	}
	scopes := make(map[string][]string, len(sent))
	for name, actions := range sent {
		arr, ok := actions.([]interface{})
		if !ok {
			return nil, &scopeError{"Scopes for resource \"" + name + "\" must be an array of actions"}
		}
		resource, known := apiscope.FindResource(name)
		if _, had := stored[name]; !known && !had {
			return nil, &scopeError{"Unknown scope \"" + name + "\""}
		}
		scopes[name] = []string{}
		for _, a := range arr {
			action, ok := a.(string)
			if !ok {
				return nil, &scopeError{"All actions in scopes must be strings"}
			}
			action = strings.TrimSpace(action)
			if !apiscope.Has(stored, name, action) {
				if err := newActionError(resource, name, action, moduleReason); err != nil {
					return nil, err
				}
			}
			scopes[name] = append(scopes[name], action)
		}
	}
	return scopes, nil
}

func newActionError(resource apiscope.Resource, name, action string, moduleReason func(module string, writes bool) string) error {
	if slices.Contains(resource.Retired, action) {
		return &scopeError{name + ":" + action + " does nothing and can no longer be added"}
	}
	a, ok := apiscope.Find(name, action)
	if !ok {
		var use []string
		for _, a := range resource.Actions {
			use = append(use, a.Key)
		}
		return &scopeError{"Unknown action \"" + action + "\" for " + name + ". Use " + strings.Join(use, ", ")}
	}
	reason := a.Unavailable
	if reason == "" {
		reason = moduleReason(resource.Module, a.Writes)
	}
	if reason != "" {
		return &scopeError{name + ":" + action + " cannot be added: " + reason}
	}
	return nil
}

// scopesCanPatch reports whether a credential with scopes can start or retry a patch run that changes a host.
func scopesCanPatch(scopes map[string][]string) bool {
	return apiscope.Has(scopes, "patching", "run")
}

// scopesCanReboot reports whether a credential with scopes can reboot a host.
func scopesCanReboot(scopes map[string][]string) bool {
	return apiscope.Has(scopes, "reboot", "run")
}
