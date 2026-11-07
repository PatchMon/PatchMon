package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

var keyListFiles = map[string]string{
	"productionKeyList": "internal/release/release.go",
	"rootKeyList":       "internal/release/roots.go",
	"edgeKeyList":       "internal/release/edgekeys.go",
	"previewKeyList":    "internal/release/previewkeys.go",
}

func keyRefs(args []string) error {
	if len(args) != 1 {
		return errors.New("key-refs takes the agent-source-code directory")
	}
	problems, err := checkKeyRefs(args[0])
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("key lists are used outside their declaring files:\n%s", strings.Join(problems, "\n"))
	}
	fmt.Println("ok: key lists are only declared and copied in their own files")
	return nil
}

// checkKeyRefs allows each key list only its declaration and append([]string(nil), list...) in its own file.
func checkKeyRefs(root string) ([]string, error) {
	var problems []string
	decls := map[string]int{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		allowed := map[*ast.Ident]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for _, id := range n.Names {
					if keyListFiles[id.Name] == rel && len(n.Names) == 1 {
						allowed[id] = true
						decls[id.Name]++
					}
				}
			case *ast.CallExpr:
				if id, ok := copiedList(n); ok && keyListFiles[id.Name] == rel {
					allowed[id] = true
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if ok && keyListFiles[id.Name] != "" && !allowed[id] {
				problems = append(problems, fmt.Sprintf("%s: %s", fset.Position(id.Pos()), id.Name))
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name, file := range keyListFiles {
		if decls[name] > 1 || (decls[name] == 0 && (name == "productionKeyList" || name == "rootKeyList")) {
			problems = append(problems, fmt.Sprintf("%s must be declared once, in %s", name, file))
		}
	}
	sort.Strings(problems)
	return problems, nil
}

func copiedList(c *ast.CallExpr) (*ast.Ident, bool) {
	fn, ok := c.Fun.(*ast.Ident)
	if !ok || fn.Name != "append" || len(c.Args) != 2 || !c.Ellipsis.IsValid() {
		return nil, false
	}
	conv, ok := c.Args[0].(*ast.CallExpr)
	if !ok || len(conv.Args) != 1 {
		return nil, false
	}
	arr, ok := conv.Fun.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return nil, false
	}
	elt, ok := arr.Elt.(*ast.Ident)
	nilArg, ok2 := conv.Args[0].(*ast.Ident)
	if !ok || !ok2 || elt.Name != "string" || nilArg.Name != "nil" {
		return nil, false
	}
	id, ok := c.Args[1].(*ast.Ident)
	return id, ok
}
