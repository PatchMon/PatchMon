package handler

import (
	"net/http"
	"strings"
	"unicode/utf8"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	searchMinQueryRunes = 2
	searchMaxQueryRunes = 200
)

// SearchHandler handles global search routes.
type SearchHandler struct {
	search      *store.SearchStore
	permissions *store.PermissionsStore
}

// NewSearchHandler creates a new search handler.
func NewSearchHandler(search *store.SearchStore, permissions *store.PermissionsStore) *SearchHandler {
	return &SearchHandler{search: search, permissions: permissions}
}

// HandleGlobalSearch handles GET /search?q=...&limit=N&include_totals=true
func (h *SearchHandler) HandleGlobalSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		Error(w, http.StatusBadRequest, "Search query parameter 'q' is required")
		return
	}
	q = normaliseSearchQuery(q)
	limit := parseIntQuery(r, "limit", store.SearchDefaultPerCategory)
	withTotals := r.URL.Query().Get("include_totals") == "true"

	var results *store.SearchResults
	if utf8.RuneCountInString(q) < searchMinQueryRunes {
		results = store.EmptySearchResults(limit)
	} else {
		scope, err := h.searchScope(r)
		if err != nil {
			Error(w, http.StatusForbidden, "Access denied")
			return
		}
		results, err = h.search.GlobalSearch(r.Context(), q, limit, scope, withTotals)
		if err != nil {
			Error(w, http.StatusInternalServerError, "Failed to perform search")
			return
		}
	}

	if withTotals {
		JSON(w, http.StatusOK, results)
		return
	}
	JSON(w, http.StatusOK, results.Results)
}

func normaliseSearchQuery(q string) string {
	q = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(q, ""), "\x00", ""))
	if utf8.RuneCountInString(q) > searchMaxQueryRunes {
		q = string([]rune(q)[:searchMaxQueryRunes])
	}
	return q
}

func (h *SearchHandler) searchScope(r *http.Request) (store.SearchScope, error) {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil {
		return store.SearchScope{}, err
	}
	hosts := middleware.HasPermission(p, "can_view_hosts")
	return store.SearchScope{
		Hosts:    hosts,
		Packages: middleware.HasPermission(p, "can_view_packages"),
		Users:    middleware.HasPermission(p, "can_view_users"),
		Docker:   hosts && hostctx.HasModule(r.Context(), "docker"),
	}, nil
}
