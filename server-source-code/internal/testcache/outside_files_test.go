package testcache

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type outsideReader struct{ pkg, test, file string }

func joinedLiterals(n ast.Node) (paths []string) {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if s, err := strconv.Unquote(lit.Value); err == nil {
				paths = append(paths, s)
			}
		}
		return paths
	}
	var parts []string
	for _, a := range call.Args {
		lit, ok := a.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			break
		}
		s, _ := strconv.Unquote(lit.Value)
		parts = append(parts, s)
	}
	return append(paths, path.Join(parts...))
}

func outsideFile(root, pkg, p string) string {
	if !strings.HasPrefix(p, "../") && p != ".." {
		return ""
	}
	target := path.Join(pkg, p)
	if target != ".." && !strings.HasPrefix(target, "../") {
		return ""
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(target))); err != nil {
		return ""
	}
	return target
}

func findOutsideReaders(root string) ([]outsideReader, int, error) {
	type decl struct {
		uses    map[string]bool
		outside string
	}
	pkgs := map[string]map[string]*decl{}
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return err
		}
		files++
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		if pkgs[pkg] == nil {
			pkgs[pkg] = map[string]*decl{}
		}
		add := func(name string, body ast.Node) {
			cur := pkgs[pkg][name]
			if cur == nil {
				cur = &decl{uses: map[string]bool{}}
				pkgs[pkg][name] = cur
			}
			ast.Inspect(body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					cur.uses[id.Name] = true
				}
				for _, s := range joinedLiterals(n) {
					if o := outsideFile(root, pkg, s); o != "" {
						cur.outside = o
					}
				}
				return true
			})
		}
		for _, dc := range f.Decls {
			switch dc := dc.(type) {
			case *ast.FuncDecl:
				add(dc.Name.Name, dc)
			case *ast.GenDecl:
				for _, sp := range dc.Specs {
					if v, ok := sp.(*ast.ValueSpec); ok {
						for _, name := range v.Names {
							add(name.Name, v)
						}
					}
				}
			}
		}
		return nil
	})
	var found []outsideReader
	for pkg, decls := range pkgs {
		for changed := true; changed; {
			changed = false
			for _, d := range decls {
				for used := range d.uses {
					if o := decls[used]; d.outside == "" && o != nil && o.outside != "" {
						d.outside, changed = o.outside, true
					}
				}
			}
		}
		for name, d := range decls {
			if d.outside != "" && strings.HasPrefix(name, "Test") {
				found = append(found, outsideReader{pkg, name, d.outside})
			}
		}
	}
	return found, files, err
}

func TestReadersOfFilesOutsideTheModuleAreNeverCached(t *testing.T) {
	root := filepath.Join("..", "..")
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^UNCACHED_TESTS := -run '([^']+)' (.+)$`).FindStringSubmatch(string(makefile))
	if m == nil {
		t.Fatal("no UNCACHED_TESTS line in the Makefile")
	}
	names, pkgs := regexp.MustCompile(m[1]), " "+m[2]+" "
	found, files, err := findOutsideReaders(root)
	if err != nil {
		t.Fatal(err)
	}
	if files < 300 || len(found) == 0 {
		t.Fatalf("checked %d test files and found %d tests that read outside the module", files, len(found))
	}
	for _, r := range found {
		if !names.MatchString(r.test) || !strings.Contains(pkgs, " ./"+r.pkg+" ") {
			t.Errorf("%s in %s reads %s, which Go's test cache does not track: add it to UNCACHED_TESTS in the Makefile and the file to server-check in lefthook.yml", r.test, r.pkg, strings.TrimPrefix(r.file, "../"))
		}
	}
}
