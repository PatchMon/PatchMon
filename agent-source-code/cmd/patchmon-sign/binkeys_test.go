package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestBinaryKeysReadsTheLinkedLists(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module patchmon-agent\n\ngo 1.21\n",
		"internal/release/r.go": `package release

var productionKeyList = []string{
	"aaa",
	"bbb",
}

var rootKeyList = []string{}

var edgeKeyList = []string{"eee"}

func Keys() []string {
	return append(append(append([]string(nil), productionKeyList...), rootKeyList...), edgeKeyList...)
}
`,
		"main.go": "package main\n\nimport \"patchmon-agent/internal/release\"\n\nfunc main() { println(len(release.Keys())) }\n",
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
	bin := filepath.Join(dir, "agent")
	cmd := exec.Command("go", "build", "-trimpath", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	lists, err := readBinaryKeyLists(bin)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lists["production"], []string{"aaa", "bbb"}) || len(lists["root"]) != 0 || !slices.Equal(lists["edge"], []string{"eee"}) {
		t.Fatalf("lists %v", lists)
	}
	if _, ok := lists["preview"]; ok {
		t.Fatal("a preview list was reported that the binary does not have")
	}
	stripped := filepath.Join(dir, "stripped")
	cmd = exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", stripped, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if _, err := readBinaryKeyLists(stripped); err == nil {
		t.Fatal("a stripped binary was read")
	}
}
