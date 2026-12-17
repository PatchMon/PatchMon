package handler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestHostFromRequest(t *testing.T) {
	entry := &hostctx.Entry{ID: "c1", Host: "ctx1.example.test", Aliases: []string{"patch.customer.test"}}
	for _, tc := range []struct {
		name   string
		header string
		entry  *hostctx.Entry
		want   string
	}{
		{"single-context, no header", "", nil, ""},
		{"no entry keeps the header", " direct.example.test ", nil, "direct.example.test"},
		{"sign-up hostname", "ctx1.example.test", entry, "ctx1.example.test"},
		{"sign-up hostname in another case is unchanged", "CTX1.example.test", entry, "CTX1.example.test"},
		{"custom domain", "patch.customer.test", entry, "ctx1.example.test"},
		{"custom domain in another case", "Patch.Customer.Test", entry, "ctx1.example.test"},
		{"appended header", "attacker.example.test, patch.customer.test", entry, "ctx1.example.test"},
	} {
		r := httptest.NewRequest("POST", "/api/v1/x", nil)
		if tc.header != "" {
			r.Header.Set("X-Forwarded-Host", tc.header)
		}
		if tc.entry != nil {
			r = r.WithContext(hostctx.WithEntry(r.Context(), tc.entry))
		}
		if got := hostFromRequest(r); got != tc.want {
			t.Errorf("%s: hostFromRequest = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A new reader of the raw header gives a context with a custom domain two identities; use hostFromRequest.
func TestForwardedHostIsReadOnlyWhereAllowed(t *testing.T) {
	allowed := map[string]int{
		"internal/context/middleware.go": 1,
		"internal/handler/calendar.go":   2,
		"internal/handler/common.go":     1,
		"internal/handler/settings.go":   1,
		"internal/middleware/cors.go":    1,
		"internal/server/router.go":      1,
	}
	root := filepath.Join("..", "..")
	found := map[string]int{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(lit.Value); err == nil && strings.EqualFold(s, "X-Forwarded-Host") {
				found[filepath.ToSlash(rel)]++
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 {
		t.Fatal("no reader found; the walk is broken")
	}
	for file, n := range found {
		if n != allowed[file] {
			t.Errorf("%s reads X-Forwarded-Host %d time(s), allowed %d", file, n, allowed[file])
		}
	}
	for file, n := range allowed {
		if found[file] != n {
			t.Errorf("%s: allow-list says %d reader(s), found %d; update the list", file, n, found[file])
		}
	}
}
