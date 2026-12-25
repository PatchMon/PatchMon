package logref

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	apiIDName  = regexp.MustCompile(`(?i)^(agent_?)?api_?id$`)
	logMethods = map[string]bool{
		"Debug": true, "Info": true, "Warn": true, "Error": true, "Log": true, "LogAttrs": true, "With": true,
		"DebugContext": true, "InfoContext": true, "WarnContext": true, "ErrorContext": true,
		"Print": true, "Printf": true, "Println": true, "Fatal": true, "Fatalf": true, "Fatalln": true, "Panicf": true,
		"Fprint": true, "Fprintf": true, "Fprintln": true, "Errorf": true,
		"WriteUnavailable": true, "recoverApplyPanic": true,
	}
)

func calleeName(call *ast.CallExpr) (pkg, name string) {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return "", f.Name
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok {
			pkg = x.Name
		}
		return pkg, f.Sel.Name
	}
	return "", ""
}

func isAPIIDKey(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	s, err := strconv.Unquote(lit.Value)
	return err == nil && apiIDName.MatchString(s)
}

// rawAPIIDs returns where src logs an API ID: as a log field, as any argument of a log call, or in an error string.
func rawAPIIDs(fset *token.FileSet, f *ast.File) []token.Position {
	var found []token.Position
	report := func(n ast.Node) { found = append(found, fset.Position(n.Pos())) }
	scan := func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if pkg, _ := calleeName(x); pkg == "logref" {
				return false
			}
		case *ast.BasicLit:
			if isAPIIDKey(x) {
				report(x)
			}
		case *ast.SelectorExpr:
			if apiIDName.MatchString(x.Sel.Name) {
				report(x)
				return false
			}
		case *ast.Ident:
			if apiIDName.MatchString(x.Name) {
				report(x)
			}
		}
		return true
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			pkg, name := calleeName(x)
			if !logMethods[name] && (pkg != "slog" || name == "New") {
				return true
			}
			for _, a := range x.Args {
				ast.Inspect(a, scan)
			}
			return false
		case *ast.CompositeLit:
			arr, ok := x.Type.(*ast.ArrayType)
			if !ok {
				return true
			}
			elem, isAny := arr.Elt.(*ast.Ident)
			_, isInterface := arr.Elt.(*ast.InterfaceType)
			if !isInterface && (!isAny || elem.Name != "any") {
				return true
			}
			for _, e := range x.Elts {
				if isAPIIDKey(e) {
					report(e)
				}
			}
		}
		return true
	})
	return found
}

func TestAPIIDsAreNeverLogged(t *testing.T) {
	root := filepath.Join("..", "..")
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		files++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, pos := range rawAPIIDs(fset, f) {
			t.Errorf("%s logs an agent API ID; log host_id, or logref.AgentKey with logref.Agent", pos)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 300 {
		t.Fatalf("checked only %d files", files)
	}
}

func TestGuardFindsRawAPIIDs(t *testing.T) {
	for src, want := range map[string]bool{
		`slog.Info("x", "api_id", id)`:                         true,
		`h.log.Warn("x", "error", err, "agent", host.ApiID)`:   true,
		`log.Debug("x", "agent", strings.ToLower(apiID))`:      true,
		`log.With("apiId", p)`:                                 true,
		`slog.Info("x", slog.String("api_id", id))`:            true,
		`log.Printf("agent %s", apiID)`:                        true,
		`_ = fmt.Errorf("no agent %s", apiID)`:                 true,
		`authfail.WriteUnavailable(w, "x", err, "api_id", id)`: true,
		`_ = []any{"api_id", id}`:                              true,
		`slog.Info("x", logref.AgentKey, logref.Agent(apiID))`: false,
		`slog.Info("x", "host_id", host.ID)`:                   false,
		`_ = map[string]any{"api_id": host.ApiID}`:             false,
		`_ = fmt.Sprintf("agent:meta:%s", apiID)`:              false,
		`_, _ = d.Queries.GetHostByApiID(ctx, apiID)`:          false,
	} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "x.go", "package x\nfunc f() {\n"+src+"\n}", parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got := len(rawAPIIDs(fset, f)) > 0; got != want {
			t.Errorf("%s: found %v, want %v", src, got, want)
		}
	}
}
