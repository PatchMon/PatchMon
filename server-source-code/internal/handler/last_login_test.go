package handler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// #730: anyone signing in with a username and password showed "Never" as last login, because one path left out the call.
func TestEverySignInRecordsLastLogin(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]struct{ file, call string }{
		"recordLastLogin":      {"auth.go", "UpdateLastLogin"},
		"completeLogin":        {"auth.go", "recordLastLogin"},
		"startSSOSession":      {"auth.go", "recordLastLogin"},
		"CompleteDiscordLogin": {"discord_two_factor.go", "startSSOSession"},
	} {
		signedIn, recorded := token.NoPos, token.NoPos
		ast.Inspect(findFunc(t, path.file, name), func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if sel, ok := c.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "SignIn" {
					signedIn = c.Pos()
				} else if ok && sel.Sel.Name == path.call {
					recorded = c.Pos()
				}
			}
			return true
		})
		if recorded == token.NoPos || recorded < signedIn {
			t.Errorf("%s does not call %s after the session is made", name, path.call)
		}
	}
}

// The two local sign-in paths must keep funnelling through completeLogin. If a
// third is added that does not, it reintroduces the same gap for that path.
func TestLocalLoginPathsGoThroughCompleteLogin(t *testing.T) {
	t.Parallel()

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "auth.go", nil, 0)
	if err != nil {
		t.Fatalf("parse auth.go: %v", err)
	}

	calls := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "completeLogin" {
			calls++
		}
		return true
	})

	if calls < 2 {
		t.Errorf("found %d calls to completeLogin, want at least 2 (plain sign-in and post-2FA)", calls)
	}
}
