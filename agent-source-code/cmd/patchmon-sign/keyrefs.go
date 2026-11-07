package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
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

// shippedTargets are the platforms sign-release.sh builds the agent for.
var shippedTargets = []string{
	"linux/amd64", "linux/arm64", "linux/386", "linux/arm",
	"freebsd/amd64", "freebsd/arm64", "freebsd/386", "freebsd/arm",
	"windows/amd64", "windows/arm64",
}

// unsafeAllowed lists the agent files that may import unsafe.
var unsafeAllowed = map[string]bool{
	"internal/winsec/winsec_windows.go":   true,
	"internal/network/network_windows.go": true,
}

const agentMain = "./cmd/patchmon-agent"

func keyRefs(args []string) error {
	if len(args) != 1 {
		return errors.New("key-refs takes the agent-source-code directory")
	}
	problems, err := checkKeyRefs(args[0], agentMain, shippedTargets)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("the agent source reaches past the key list checks:\n%s", strings.Join(problems, "\n"))
	}
	fmt.Println("ok: key lists are only declared and copied in their own files; no linkname into the agent, non-Go sources, unsafe outside the allowlist, symlinks, vendor tree or local replace")
	return nil
}

const linknameDirective = "//go:" + "linkname"

type listedPackage struct {
	ImportPath string
	Dir        string
	Module     *struct{ Path string }
	Error      *struct{ Err string }

	GoFiles, CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles, SwigFiles, SwigCXXFiles, SysoFiles []string
}

// listPackages asks the go command which files a target compiles into main; it reads metadata and runs no package code.
func listPackages(root, main, target string) ([]listedPackage, error) {
	goos, goarch, _ := strings.Cut(target, "/")
	cmd := exec.Command("go", "list", "-deps", "-json", main)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "GOARM=6", "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list for %s: %w: %s", target, err, strings.TrimSpace(stderr.String()))
	}
	var pkgs []listedPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", target, err)
		}
		if p.Error != nil {
			return nil, fmt.Errorf("go list for %s: %s: %s", target, p.ImportPath, p.Error.Err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

func modulePath(goMod string) (string, error) {
	data, err := os.ReadFile(goMod)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
			return strings.Trim(f[1], "\"`"), nil
		}
	}
	return "", errors.New("go.mod has no module line")
}

// checkKeyRefs checks the files the go command compiles into main for each target: each key list is only declared
// and copied with append([]string(nil), list...) in its own file, no linkname directive reaches into the module, and
// the module has no non-Go sources and imports unsafe only where allowed. The tree may hold no symlink, vendor
// directory or local replace. These guard against accidental or naive change; the release diff review is the control.
func checkKeyRefs(root, main string, targets []string) ([]string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return nil, err
	}
	mod, err := modulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	problems, err := localReplaces(filepath.Join(root, "go.mod"))
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := relTo(root, p)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			problems = append(problems, rel+": symlinks are refused")
		case d.IsDir() && d.Name() == ".git":
			return filepath.SkipDir
		case d.IsDir() && d.Name() == "vendor":
			problems = append(problems, rel+": vendor directories are refused")
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ours, scanned := map[string]bool{}, map[string]bool{}
	for _, target := range targets {
		pkgs, err := listPackages(root, main, target)
		if err != nil {
			return nil, err
		}
		for _, pkg := range pkgs {
			own := pkg.Module != nil && pkg.Module.Path == mod
			if own {
				for _, list := range [][]string{pkg.CgoFiles, pkg.CFiles, pkg.CXXFiles, pkg.MFiles, pkg.HFiles, pkg.FFiles, pkg.SFiles, pkg.SwigFiles, pkg.SwigCXXFiles, pkg.SysoFiles} {
					for _, f := range list {
						problems = append(problems, fmt.Sprintf("%s: non-Go and cgo sources are refused (%s)", relTo(root, filepath.Join(pkg.Dir, f)), target))
					}
				}
			}
			for _, f := range pkg.GoFiles {
				p := filepath.Join(pkg.Dir, f)
				if own {
					ours[p] = true
				}
				if scanned[p] {
					continue
				}
				scanned[p] = true
				lines, err := linknames(p, mod, own)
				if err != nil {
					return nil, err
				}
				for _, line := range lines {
					problems = append(problems, fmt.Sprintf("%s:%d: a linkname directive into %s is refused", relTo(root, p), line, mod))
				}
			}
		}
	}
	files := make([]string, 0, len(ours))
	for p := range ours {
		files = append(files, p)
	}
	sort.Strings(files)
	decls := map[string]int{}
	for _, p := range files {
		found, err := checkSource(root, p, decls)
		if err != nil {
			return nil, err
		}
		problems = append(problems, found...)
	}
	for name, file := range keyListFiles {
		if decls[name] > 1 || (decls[name] == 0 && (name == "productionKeyList" || name == "rootKeyList")) {
			problems = append(problems, fmt.Sprintf("%s must be declared once, in %s", name, file))
		}
	}
	sort.Strings(problems)
	return problems, nil
}

func relTo(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

// linknames returns the lines of linkname directives that reach into mod; inside mod every one counts.
func linknames(p, mod string, own bool) ([]int, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var lines []int
	for i, line := range strings.Split(string(data), "\n") {
		at := strings.Index(line, linknameDirective)
		if at < 0 {
			continue
		}
		f := strings.Fields(line[at+len(linknameDirective):])
		if own || (len(f) >= 2 && (strings.HasPrefix(f[1], mod+"/") || strings.HasPrefix(f[1], mod+"."))) {
			lines = append(lines, i+1)
		}
	}
	return lines, nil
}

func checkSource(root, p string, decls map[string]int) ([]string, error) {
	rel := relTo(root, p)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rel, err)
	}
	var problems []string
	for _, imp := range f.Imports {
		if imp.Path.Value == `"unsafe"` && !unsafeAllowed[rel] {
			problems = append(problems, rel+": importing unsafe is refused outside the allowlist")
		}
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
			problems = append(problems, fmt.Sprintf("%s:%d: %s", rel, fset.Position(id.Pos()).Line, id.Name))
		}
		return true
	})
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
