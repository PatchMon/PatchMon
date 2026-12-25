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
	apiIDName  = regexp.MustCompile(`(?i)^[a-z0-9_]*api_?id$`)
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
		switch x := f.X.(type) {
		case *ast.Ident:
			pkg = x.Name
		case *ast.CallExpr:
			if p, _ := calleeName(x); p == "slog" {
				pkg = p
			}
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

type finding struct {
	pos     token.Position
	problem string
}

const (
	apiIDProblem = "logs an agent API ID; log host_id, or logref.AgentKey with logref.Agent. This guard does not follow local aliases such as id := host.ApiID"
	pathProblem  = "logs a raw request URL on a logger that does not redact paths; use middleware.LogPath"
)

func rawURLs(call *ast.CallExpr, report func(ast.Node, string)) {
	for _, a := range call.Args {
		ast.Inspect(a, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				if pkg, name := calleeName(x); pkg == "logref" || name == "RedactPath" {
					return false
				}
			case *ast.SelectorExpr:
				if x.Sel.Name == "URL" || x.Sel.Name == "RequestURI" {
					report(x, pathProblem)
					return false
				}
			}
			return true
		})
	}
}

func findRawLogValues(fset *token.FileSet, f *ast.File) []finding {
	var found []finding
	add := func(n ast.Node, problem string) { found = append(found, finding{fset.Position(n.Pos()), problem}) }
	report := func(n ast.Node) { add(n, apiIDProblem) }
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
			if name == "append" && pkg == "" {
				for _, a := range x.Args {
					if isAPIIDKey(a) {
						report(a)
					}
				}
				return true
			}
			if (pkg == "slog" && name != "New") || pkg == "authfail" {
				rawURLs(x, add)
			}
			if !logMethods[name] && (pkg != "slog" || name == "New") && (pkg != "errors" || name != "New") {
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

func TestLogCallsCarryNoRawAPIIDOrURL(t *testing.T) {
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
		for _, f := range findRawLogValues(fset, f) {
			t.Errorf("%s %s", f.pos, f.problem)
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

func TestGuardFindsRawValuesButNotLocalAliases(t *testing.T) {
	for src, want := range map[string]bool{
		`slog.Info("x", "api_id", id)`:                               true,
		`h.log.Warn("x", "error", err, "agent", host.ApiID)`:         true,
		`log.Debug("x", "agent", strings.ToLower(apiID))`:            true,
		`log.With("apiId", p)`:                                       true,
		`slog.Info("x", slog.String("api_id", id))`:                  true,
		`log.Printf("agent %s", apiID)`:                              true,
		`_ = fmt.Errorf("no agent %s", apiID)`:                       true,
		`authfail.WriteUnavailable(w, "x", err, "api_id", id)`:       true,
		`_ = errors.New("no agent " + apiID)`:                        true,
		`_ = errors.New("no agent " + host.ApiID)`:                   true,
		`args = append(args, "api_id", id)`:                          true,
		`slog.Info("x", append(attrs, "apiId", id)...)`:              true,
		`slog.Info("x", "host_api_id", id)`:                          true,
		`slog.Info("x", "agent", hostApiID)`:                         true,
		`slog.Info("x", "path", r.URL.Path)`:                         true,
		`slog.Info("x", "url", r.URL.String())`:                      true,
		`slog.Info("x", "url", r.URL)`:                               true,
		`slog.Info("x", "uri", r.RequestURI)`:                        true,
		`slog.Default().Info("x", "path", r.URL.Path)`:               true,
		`authfail.WriteUnavailable(w, "x", err, "path", r.URL.Path)`: true,
		`slog.Info("x", "path", LogPath(r))`:                         false,
		`slog.Info("x", "path", middleware.RedactPath(r.URL.Path))`:  false,
		`log.Info("x", "path", r.URL.Path)`:                          false,
		`_ = errors.New("missing api_id")`:                           false,
		`id := host.ApiID; slog.Info("x", "agent", id)`:              false,
		`_ = []any{"api_id", id}`:                                    true,
		`slog.Info("x", logref.AgentKey, logref.Agent(apiID))`:       false,
		`slog.Info("x", "host_id", host.ID)`:                         false,
		`_ = map[string]any{"api_id": host.ApiID}`:                   false,
		`_ = fmt.Sprintf("agent:meta:%s", apiID)`:                    false,
		`_, _ = d.Queries.GetHostByApiID(ctx, apiID)`:                false,
	} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "x.go", "package x\nfunc f() {\n"+src+"\n}", parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got := len(findRawLogValues(fset, f)) > 0; got != want {
			t.Errorf("%s: found %v, want %v", src, got, want)
		}
	}
}
