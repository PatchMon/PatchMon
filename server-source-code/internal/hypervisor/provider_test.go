package hypervisor

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Behaviour must come from a node's capabilities. Files listed here only pick a logo or text, or belong to enrolment.
var mayNameAPlatform = map[string]bool{
	"frontend/src/components/AddHostWizard.jsx":                 true,
	"frontend/src/components/dashboard/osDistributionGroups.js": true,
	"frontend/src/pages/settings/Integrations.jsx":              true,
	"frontend/src/utils/hypervisorText.js":                      true,
	"frontend/src/utils/osIcons.jsx":                            true,
	"frontend/src/utils/repoOsIcon.js":                          true,
}

func TestNoCodeTestsForAPlatform(t *testing.T) {
	quoted := regexp.MustCompile("[\"'`]proxmox[\"'`]")
	root := filepath.Join("..", "..", "..")
	files := 0
	for _, dir := range []string{"server-source-code", "frontend/src"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", "dist", "testdata", "__tests__", ".git":
					return filepath.SkipDir
				}
				return nil
			}
			ext := filepath.Ext(path)
			if (ext != ".go" && ext != ".sql" && ext != ".js" && ext != ".jsx") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files++
			rel, _ := filepath.Rel(root, path)
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if quoted.Match(b) && !mayNameAPlatform[filepath.ToSlash(rel)] {
				t.Errorf("%s names a platform; use the capabilities the node reports", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 500 {
		t.Fatalf("only %d files checked", files)
	}
}
