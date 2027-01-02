package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

const (
	SearchDefaultPerCategory = 10
	SearchMaxPerCategory     = 50
)

var searchCategories = []string{
	"host", "package", "repository", "host_group", "user", "docker_container", "docker_image",
}

type SearchResult struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
}

type SearchResults struct {
	Results []SearchResult   `json:"results"`
	Totals  map[string]int64 `json:"totals"`
	Limit   int              `json:"limit"`
}

// SearchScope.Hosts also covers repositories and host groups.
type SearchScope struct {
	Hosts    bool
	Packages bool
	Users    bool
	Docker   bool
}

type SearchStore struct {
	db database.DBProvider
}

func NewSearchStore(db database.DBProvider) *SearchStore {
	return &SearchStore{db: db}
}

func ClampSearchLimit(limit int) int {
	if limit <= 0 {
		return SearchDefaultPerCategory
	}
	if limit > SearchMaxPerCategory {
		return SearchMaxPerCategory
	}
	return limit
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// ContainsPattern must be paired with ILIKE ... ESCAPE '\'.
func ContainsPattern(q string) string {
	return "%" + likeEscaper.Replace(q) + "%"
}

func EmptySearchResults(perCategory int) *SearchResults {
	out := &SearchResults{
		Results: []SearchResult{},
		Totals:  make(map[string]int64, len(searchCategories)),
		Limit:   ClampSearchLimit(perCategory),
	}
	for _, c := range searchCategories {
		out.Totals[c] = 0
	}
	return out
}

// GlobalSearch counts totals only when withTotals is set; categories outside scope always report zero.
func (s *SearchStore) GlobalSearch(ctx context.Context, query string, perCategory int, scope SearchScope, withTotals bool) (*SearchResults, error) {
	d := s.db.DB(ctx)
	out := EmptySearchResults(perCategory)
	pattern := ContainsPattern(query)
	rows, err := d.Queries.GlobalSearch(ctx, db.GlobalSearchParams{
		Pattern:         pattern,
		PerCategory:     int32(out.Limit),
		IncludeHosts:    scope.Hosts,
		IncludePackages: scope.Packages,
		IncludeUsers:    scope.Users,
		IncludeDocker:   scope.Docker,
	})
	if err != nil {
		return nil, fmt.Errorf("global search: %w", err)
	}
	for _, r := range rows {
		out.Results = append(out.Results, SearchResult{ID: r.ID, Name: r.Name, Type: r.Type, Description: r.Description})
	}
	if !withTotals {
		return out, nil
	}
	c, err := d.Queries.GlobalSearchCounts(ctx, db.GlobalSearchCountsParams{
		Pattern:         pattern,
		IncludeHosts:    scope.Hosts,
		IncludePackages: scope.Packages,
		IncludeUsers:    scope.Users,
		IncludeDocker:   scope.Docker,
	})
	if err != nil {
		return nil, fmt.Errorf("global search counts: %w", err)
	}
	out.Totals["host"] = c.Hosts
	out.Totals["package"] = c.Packages
	out.Totals["repository"] = c.Repositories
	out.Totals["host_group"] = c.HostGroups
	out.Totals["user"] = c.Users
	out.Totals["docker_container"] = c.DockerContainers
	out.Totals["docker_image"] = c.DockerImages
	return out, nil
}
