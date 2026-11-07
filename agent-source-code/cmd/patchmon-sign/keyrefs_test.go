package main

import (
	"os"
	"path/filepath"
	"testing"
)

const goodRelease = `package release

var productionKeyList = []string{
	"k",
}

func ProductionKeys() []string {
	return append([]string(nil), productionKeyList...)
}
`

const goodRoots = `package release

var rootKeyList = []string{}

func RootKeys() []string { return append([]string(nil), rootKeyList...) }
`

const goodMain = "package main\n\nimport \"patchmon-agent/internal/release\"\n\nfunc main() { println(len(release.ProductionKeys()), len(release.RootKeys())) }\n"

func mainImporting(path string) string {
	return "package main\n\nimport (\n\t\"patchmon-agent/internal/release\"\n\t_ \"" + path + "\"\n)\n\nfunc main() { println(len(release.ProductionKeys()), len(release.RootKeys())) }\n"
}

var testTargets = []string{"linux/amd64"}

func keyTree(t *testing.T, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":                      "module patchmon-agent\n\ngo 1.21\n",
		"internal/release/release.go": goodRelease,
		"internal/release/roots.go":   goodRoots,
		"cmd/patchmon-agent/main.go":  goodMain,
	}
	for k, v := range extra {
		files[k] = v
	}
	for p, body := range files {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func check(t *testing.T, dir string) ([]string, error) {
	t.Helper()
	return checkKeyRefs(dir, agentMain, testTargets)
}

func TestKeyRefsOnThisRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("lists every shipped target")
	}
	if problems, err := checkKeyRefs("../..", agentMain, shippedTargets); err != nil || len(problems) != 0 {
		t.Fatalf("this repository: %v %v", problems, err)
	}
}

func TestKeyRefsAllowsOnlyDeclarationAndCopies(t *testing.T) {
	if problems, err := check(t, keyTree(t, nil)); err != nil || len(problems) != 0 {
		t.Fatalf("clean tree: %v %v", problems, err)
	}
	evil := "package evil\n\nimport _ \"unsafe\"\n\n" + linknameDirective + " prod patchmon-agent/internal/release.productionKeyList\nvar prod []string\n\nfunc init() { prod = append(prod, \"x\") }\n"
	bad := map[string]map[string]string{
		"alias in the declaring file":  {"internal/release/release.go": goodRelease + "\nfunc init() { pk := productionKeyList; pk[0] = \"x\" }\n"},
		"function returning the slice": {"internal/release/roots.go": goodRoots + "\nfunc leak() []string { return rootKeyList }\n"},
		"spaced index":                 {"internal/release/release.go": goodRelease + "\nfunc init() { productionKeyList [0] = \"x\" }\n"},
		"use in another file":          {"internal/release/other.go": "package release\n\nfunc init() { _ = append([]string(nil), rootKeyList...) }\n"},
		"second declaration":           {"internal/release/other.go": "package release\n\nvar rootKeyList = []string{\"x\"}\n"},
		"missing declaration":          {"internal/release/roots.go": "package release\n\nfunc RootKeys() []string { return nil }\n"},
		"copy into the list":           {"internal/release/release.go": goodRelease + "\nfunc init() { copy(productionKeyList, []string{\"x\"}) }\n"},
		"linkname from another package": {
			"internal/evil/evil.go":      evil,
			"cmd/patchmon-agent/main.go": mainImporting("patchmon-agent/internal/evil"),
		},
		"linkname in an imported testdata package": {
			"internal/x/testdata/evil/evil.go": evil,
			"cmd/patchmon-agent/main.go":       mainImporting("patchmon-agent/internal/x/testdata/evil"),
		},
		"unsafe outside the allowlist": {
			"internal/evil/evil.go":      "package evil\n\nimport \"unsafe\"\n\nvar _ = unsafe.Sizeof(0)\n",
			"cmd/patchmon-agent/main.go": mainImporting("patchmon-agent/internal/evil"),
		},
		"assembly": {
			"internal/evil/evil.go":      "package evil\n\nfunc f()\n\nvar _ = f\n",
			"internal/evil/evil_amd64.s": "TEXT ·f(SB),0,$0\n\tRET\n",
			"cmd/patchmon-agent/main.go": mainImporting("patchmon-agent/internal/evil"),
		},
		"syso":                     {"cmd/patchmon-agent/rsrc.syso": "x"},
		"vendor tree":              {"vendor/modules.txt": "# x\n"},
		"local replace":            {"go.mod": "module patchmon-agent\n\ngo 1.21\n\nreplace golang.org/x/sys => ./sys\n"},
		"local replace in a block": {"go.mod": "module patchmon-agent\n\ngo 1.21\n\nreplace (\n\tgolang.org/x/sys v0.1.0 => ../sys // fork\n)\n"},
		"tab-separated replace":    {"go.mod": "module patchmon-agent\n\ngo 1.21\n\nreplace\tgolang.org/x/sys\t=>\t./sys\n"},
	}
	for name, files := range bad {
		problems, err := check(t, keyTree(t, files))
		if err == nil && len(problems) == 0 {
			t.Errorf("%s: not refused", name)
		}
	}
	cgo := map[string]string{
		"internal/evil/evil.go":      "package evil\n",
		"internal/evil/x.c":          "int x;\n",
		"cmd/patchmon-agent/main.go": mainImporting("patchmon-agent/internal/evil"),
	}
	if problems, err := check(t, keyTree(t, cgo)); err != nil || len(problems) != 0 {
		t.Errorf("a C source that CGO_ENABLED=0 never compiles was refused: %v %v", problems, err)
	}
	allowed := map[string]map[string]string{
		"linkname in a test file":      {"internal/evil/evil_test.go": "package evil\n\n" + linknameDirective + " x y\n"},
		"package main does not import": {"internal/evil/evil.go": evil},
		"replace to another version":   {"go.mod": "module patchmon-agent\n\ngo 1.21\n\nreplace golang.org/x/sys => golang.org/x/sys v0.2.0\n"},
	}
	for name, files := range allowed {
		if problems, err := check(t, keyTree(t, files)); err != nil || len(problems) != 0 {
			t.Errorf("%s: refused: %v %v", name, problems, err)
		}
	}
}

func TestKeyRefsRefusesSymlinks(t *testing.T) {
	dir := keyTree(t, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "internal", "linked")); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if problems, err := check(t, dir); err == nil && len(problems) == 0 {
		t.Fatal("a symlinked directory was not refused")
	}
}

func TestLinknamesOutsideTheModuleCountOnlyIntoIt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dep.go")
	body := "package dep\n\n" +
		linknameDirective + " nanotime runtime.nanotime\n" +
		linknameDirective + " keys patchmon-agent/internal/release.productionKeyList\n" +
		linknameDirective + " other patchmon-agentx/internal.x\n" +
		linknameDirective + " pkg patchmon-agent.x\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := linknames(p, "patchmon-agent", false)
	if err != nil || len(lines) != 2 || lines[0] != 4 || lines[1] != 6 {
		t.Fatalf("a dependency's linknames: %v %v", lines, err)
	}
	if lines, err := linknames(p, "patchmon-agent", true); err != nil || len(lines) != 4 {
		t.Fatalf("our module's linknames: %v %v", lines, err)
	}
}

func TestTabSeparatedLocalReplaceIsNamed(t *testing.T) {
	dir := keyTree(t, map[string]string{"go.mod": "module patchmon-agent\n\ngo 1.21\n\nreplace\tgolang.org/x/sys\t=>\t./sys\n"})
	if _, problems, err := readGoMod(dir); err != nil || len(problems) != 1 {
		t.Fatalf("problems %v err %v", problems, err)
	}
}
