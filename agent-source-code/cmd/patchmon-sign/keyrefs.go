package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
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
		return fmt.Errorf("the agent source reaches past the key list checks:\n%s", strings.Join(problems, "\n"))
	}
	fmt.Println("ok: key lists are only declared and copied in their own files; no linkname directive, non-Go sources, vendor tree or local replace")
	return nil
}

const linknameDirective = "go:" + "linkname"

var nonGoSource = map[string]bool{
	".s": true, ".S": true, ".sx": true, ".syso": true, ".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true,
	".hh": true, ".hpp": true, ".hxx": true, ".m": true, ".mm": true, ".f": true, ".F": true, ".for": true, ".f90": true,
	".swig": true, ".swigcxx": true,
}

// checkKeyRefs allows each key list only its declaration and append([]string(nil), list...) in its own file, and
// refuses what could reach the lists without naming them: linkname directives, non-Go sources, a vendor tree, a local replace.
func checkKeyRefs(root string) ([]string, error) {
	var problems []string
	decls := map[string]int{}
	modProblems, err := localReplaces(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	problems = append(problems, modProblems...)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch d.Name() {
			case "testdata", ".git":
				return filepath.SkipDir
			case "vendor":
				problems = append(problems, rel+": vendor directories are refused")
				return filepath.SkipDir
			}
			return nil
		}
		if nonGoSource[filepath.Ext(p)] {
			problems = append(problems, rel+": non-Go source files are refused")
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(linknameDirective)) {
			problems = append(problems, rel+": a linkname directive is refused")
		}
		if strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, data, parser.SkipObjectResolution)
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

func localReplaces(goMod string) ([]string, error) {
	data, err := os.ReadFile(goMod)
	if err != nil {
		return nil, err
	}
	var problems []string
	inBlock := false
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if c := strings.Index(line, "//"); c >= 0 {
			line = strings.TrimSpace(line[:c])
		}
		var spec string
		switch {
		case inBlock && line == ")":
			inBlock = false
			continue
		case inBlock:
			spec = line
		case line == "replace (" || strings.HasPrefix(line, "replace("):
			inBlock = true
			continue
		case strings.HasPrefix(line, "replace "):
			spec = strings.TrimPrefix(line, "replace ")
		default:
			continue
		}
		_, target, ok := strings.Cut(spec, "=>")
		if !ok {
			continue
		}
		target = strings.Trim(strings.TrimSpace(target), "\"`")
		if strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") || strings.HasPrefix(target, "/") || target == "." || target == ".." {
			problems = append(problems, fmt.Sprintf("go.mod:%d: a replace to a local path is refused", i+1))
		}
	}
	return problems, nil
}
