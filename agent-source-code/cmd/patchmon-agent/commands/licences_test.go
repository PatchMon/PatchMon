package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLicencesPrintsEveryTextWithoutStartingTheAgent(t *testing.T) {
	oldManager, oldLogger, oldConfig := cfgManager, logger, configFile
	cfgManager, logger, configFile = nil, nil, filepath.Join(t.TempDir(), "config.yml")
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	t.Cleanup(func() {
		cfgManager, logger, configFile = oldManager, oldLogger, oldConfig
		rootCmd.SetOut(nil)
		rootCmd.SetArgs(nil)
	})
	module := filepath.Join("..", "..", "..")
	for _, name := range []string{"licences", "licenses"} {
		out.Reset()
		rootCmd.SetArgs([]string{name})
		if err := rootCmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if cfgManager != nil || logger != nil {
			t.Fatalf("%s initialised the agent", name)
		}
		for _, file := range []string{"LICENSE", "ee/LICENSE", "THIRD-PARTY-NOTICES"} {
			want, err := os.ReadFile(filepath.Join(module, file))
			if os.IsNotExist(err) && file == "ee/LICENSE" {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), string(want)) {
				t.Errorf("%s does not print %s", name, file)
			}
		}
	}
}
