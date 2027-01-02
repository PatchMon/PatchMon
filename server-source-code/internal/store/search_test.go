package store

import (
	"context"
	"fmt"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestClampSearchLimit(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want int }{
		{-1, SearchDefaultPerCategory},
		{0, SearchDefaultPerCategory},
		{1, 1},
		{25, 25},
		{SearchMaxPerCategory, SearchMaxPerCategory},
		{SearchMaxPerCategory + 1, SearchMaxPerCategory},
	}
	for _, tc := range cases {
		if got := ClampSearchLimit(tc.in); got != tc.want {
			t.Errorf("ClampSearchLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

var allScope = SearchScope{Hosts: true, Packages: true, Users: true, Docker: true}

func TestContainsPattern(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"ssh":     "%ssh%",
		"_":       `%\_%`,
		"%":       `%\%%`,
		`a\b`:     `%a\\b%`,
		"50%_off": `%50\%\_off%`,
	}
	for in, want := range cases {
		if got := ContainsPattern(in); got != want {
			t.Errorf("ContainsPattern(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGlobalSearchPerCategoryLimitAndTotals(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewSearchStore(d)
	prefix := "srch" + uuid.New().String()[:8]
	const seeded = 60
	for i := range seeded {
		if _, err := d.Exec(ctx, `INSERT INTO packages (id, name, updated_at) VALUES ($1, $2, NOW())`,
			uuid.New().String(), fmt.Sprintf("%s-pkg-%02d", prefix, i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(ctx, `INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $2, NOW())`,
		uuid.New().String(), prefix+"-group"); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		limit     int
		wantLimit int
	}{
		{"default", 0, SearchDefaultPerCategory},
		{"explicit", 3, 3},
		{"clamped", 500, SearchMaxPerCategory},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := s.GlobalSearch(ctx, prefix, tc.limit, allScope, true)
			if err != nil {
				t.Fatal(err)
			}
			if out.Limit != tc.wantLimit {
				t.Errorf("Limit = %d, want %d", out.Limit, tc.wantLimit)
			}
			if out.Totals["package"] != seeded || out.Totals["host_group"] != 1 || out.Totals["host"] != 0 {
				t.Errorf("totals = %v", out.Totals)
			}
			if len(out.Totals) != len(searchCategories) {
				t.Errorf("totals has %d keys, want %d", len(out.Totals), len(searchCategories))
			}
			var pkgs []string
			for i, r := range out.Results {
				if r.Type == "package" {
					pkgs = append(pkgs, r.Name)
				}
				if i > 0 && r.Type == "package" && out.Results[i-1].Type == "host_group" {
					t.Error("package results must come before host_group results")
				}
			}
			if len(pkgs) != tc.wantLimit {
				t.Fatalf("got %d packages, want %d", len(pkgs), tc.wantLimit)
			}
			for i, n := range pkgs {
				if want := fmt.Sprintf("%s-pkg-%02d", prefix, i); n != want {
					t.Errorf("package %d = %q, want %q", i, n, want)
				}
			}
		})
	}

	t.Run("no matches", func(t *testing.T) {
		out, err := s.GlobalSearch(ctx, prefix+"-nothing", 10, allScope, true)
		if err != nil {
			t.Fatal(err)
		}
		if out.Results == nil || len(out.Results) != 0 || out.Totals["package"] != 0 {
			t.Errorf("got %+v", out)
		}
	})

	t.Run("scope hides categories and their totals", func(t *testing.T) {
		out, err := s.GlobalSearch(ctx, prefix, 10, SearchScope{Hosts: true}, true)
		if err != nil {
			t.Fatal(err)
		}
		if out.Totals["package"] != 0 || out.Totals["host_group"] != 1 || len(out.Totals) != len(searchCategories) {
			t.Errorf("totals = %v", out.Totals)
		}
		for _, r := range out.Results {
			if r.Type == "package" {
				t.Fatalf("package returned without package scope: %+v", r)
			}
		}
	})

	t.Run("totals skipped unless requested", func(t *testing.T) {
		out, err := s.GlobalSearch(ctx, prefix, 10, allScope, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Results) == 0 || out.Totals["package"] != 0 {
			t.Errorf("results=%d totals=%v", len(out.Results), out.Totals)
		}
	})

	t.Run("wildcards match literally", func(t *testing.T) {
		lit := prefix + "_lit%"
		if _, err := d.Exec(ctx, `INSERT INTO packages (id, name, updated_at) VALUES ($1, $2, NOW())`, uuid.New().String(), lit); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{prefix + "_", prefix + "_lit%"} {
			out, err := s.GlobalSearch(ctx, q, 50, allScope, true)
			if err != nil {
				t.Fatal(err)
			}
			if out.Totals["package"] != 1 || len(out.Results) != 1 || out.Results[0].Name != lit {
				t.Errorf("q=%q: totals=%v results=%+v", q, out.Totals, out.Results)
			}
		}
	})
}
