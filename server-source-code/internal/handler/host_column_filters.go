package handler

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	hostColumnFilterMaxValues   = 50
	hostColumnFilterMaxValueLen = 200
	hostColumnBlankValue        = "~blank"
	hostColumnNoGroupValue      = "~none"
)

var errHostColumnFilter = errors.New("invalid column filter")

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func hostColumnValues(q url.Values, key string, normalise func(string) (string, bool)) ([]string, error) {
	raw := q[key]
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > hostColumnFilterMaxValues {
		return nil, errHostColumnFilter
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if len(v) > hostColumnFilterMaxValueLen || !utf8.ValidString(v) {
			return nil, errHostColumnFilter
		}
		if v == hostColumnBlankValue {
			v = ""
		} else if normalise != nil {
			var ok bool
			if v, ok = normalise(v); !ok {
				return nil, errHostColumnFilter
			}
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out, nil
}

func hostColumnBools(q url.Values, key string) ([]bool, error) {
	vals, err := hostColumnValues(q, key, func(v string) (string, bool) {
		return v, v == "true" || v == "false"
	})
	if err != nil {
		return nil, err
	}
	out := make([]bool, 0, len(vals))
	for _, v := range vals {
		if v == "" {
			return nil, errHostColumnFilter
		}
		out = append(out, v == "true")
	}
	return out, nil
}

func escapeLikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func hostColumnContains(q url.Values, key string, allowBlank bool) (*string, error) {
	if !q.Has(key) {
		return nil, nil
	}
	v := strings.TrimSpace(q.Get(key))
	if len(v) > hostColumnFilterMaxValueLen || !utf8.ValidString(v) {
		return nil, errHostColumnFilter
	}
	if v == hostColumnBlankValue {
		if !allowBlank {
			return nil, errHostColumnFilter
		}
		empty := ""
		return &empty, nil
	}
	if v == "" {
		return nil, nil
	}
	escaped := escapeLikePattern(v)
	return &escaped, nil
}

// parseHostColumnFilters reads repeated list params (fOs=a&fOs=b) and single
// "contains" params; "~blank" selects empty values.
func parseHostColumnFilters(q url.Values) (store.HostColumnFilters, error) {
	var (
		f   store.HostColumnFilters
		err error
	)
	lower := func(v string) (string, bool) { return strings.ToLower(v), true }
	integrations := func(v string) (string, bool) {
		return v, v == "docker" || v == "compliance" || v == "none"
	}
	group := func(v string) (string, bool) { return v, true }
	for _, p := range []struct {
		dst  *[]string
		key  string
		norm func(string) (string, bool)
	}{
		{&f.OS, "fOs", lower},
		{&f.OSVersion, "fOsVersion", nil},
		{&f.AgentVersion, "fAgentVersion", nil},
		{&f.ConfigVersion, "fConfigVersion", nil},
		{&f.SSGVersion, "fSsgVersion", nil},
		{&f.Group, "fGroup", group},
		{&f.Integrations, "fIntegrations", integrations},
	} {
		if *p.dst, err = hostColumnValues(q, p.key, p.norm); err != nil {
			return f, err
		}
	}
	for _, g := range f.Group {
		if g == "" {
			return f, errHostColumnFilter
		}
	}
	for _, i := range f.Integrations {
		if i == "" {
			return f, errHostColumnFilter
		}
	}
	if f.AutoUpdate, err = hostColumnBools(q, "fAutoUpdate"); err != nil {
		return f, err
	}
	if f.NeedsReboot, err = hostColumnBools(q, "fNeedsReboot"); err != nil {
		return f, err
	}
	for _, p := range []struct {
		dst        **string
		key        string
		allowBlank bool
	}{
		{&f.Name, "fName", false},
		{&f.Hostname, "fHostname", true},
		{&f.IP, "fIp", true},
		{&f.Notes, "fNotes", true},
	} {
		if *p.dst, err = hostColumnContains(q, p.key, p.allowBlank); err != nil {
			return f, err
		}
	}
	return f, nil
}

// HostFacets handles GET /dashboard/hosts/facets.
func (h *DashboardHandler) HostFacets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	column := q.Get("column")
	if !store.HostFacetColumns[column] {
		Error(w, http.StatusBadRequest, "Unsupported facet column")
		return
	}
	params, ok := hostsListParamsFromQuery(w, q)
	if !ok {
		return
	}
	h.attachConnectedAgents(r, &params, column)
	search := truncateUTF8(strings.TrimSpace(q.Get("q")), 100)
	if !utf8.ValidString(search) {
		Error(w, http.StatusBadRequest, "Invalid search text")
		return
	}
	res, err := h.dashboard.GetHostColumnFacet(r.Context(), column, escapeLikePattern(search), parseIntQuery(r, "limit", 50), params)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load column values")
		return
	}
	JSON(w, http.StatusOK, res)
}
