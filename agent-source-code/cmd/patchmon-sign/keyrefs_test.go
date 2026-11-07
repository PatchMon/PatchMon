package main

import (
	"os"
	"path/filepath"
	"strings"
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

func keyTree(t *testing.T, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"internal/release/release.go": goodRelease, "internal/release/roots.go": goodRoots}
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

func TestKeyRefsAllowsOnlyDeclarationAndCopies(t *testing.T) {
	if problems, err := checkKeyRefs(keyTree(t, nil)); err != nil || len(problems) != 0 {
		t.Fatalf("clean tree: %v %v", problems, err)
	}
	if problems, err := checkKeyRefs("../.."); err != nil || len(problems) != 0 {
		t.Fatalf("this repository: %v %v", problems, err)
	}
	bad := map[string]map[string]string{
		"alias in the declaring file":  {"internal/release/release.go": goodRelease + "\nfunc init() { pk := productionKeyList; pk[0] = \"x\" }\n"},
		"function returning the slice": {"internal/release/roots.go": goodRoots + "\nfunc leak() []string { return rootKeyList }\n"},
		"spaced index":                 {"internal/release/release.go": goodRelease + "\nfunc init() { productionKeyList [0] = \"x\" }\n"},
		"use in another file":          {"internal/release/other.go": "package release\n\nfunc init() { _ = append([]string(nil), rootKeyList...) }\n"},
		"second declaration":           {"internal/release/other.go": "package release\n\nvar rootKeyList = []string{\"x\"}\n"},
		"missing declaration":          {"internal/release/roots.go": "package release\n"},
		"copy into the list":           {"internal/release/release.go": goodRelease + "\nfunc init() { copy(productionKeyList, []string{\"x\"}) }\n"},
	}
	for name, files := range bad {
		problems, err := checkKeyRefs(keyTree(t, files))
		if err != nil || len(problems) == 0 {
			t.Errorf("%s: not refused (%v)", name, err)
		}
	}
	if _, err := checkKeyRefs(keyTree(t, map[string]string{"x.go": "package x\nfunc {"})); err == nil || !strings.Contains(err.Error(), "x.go") {
		t.Errorf("unparsable file: %v", err)
	}
}
