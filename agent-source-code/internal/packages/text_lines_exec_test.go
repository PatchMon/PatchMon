//go:build !windows

package packages

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestPacmanListsReadLinesOfAnyLength(t *testing.T) {
	long := strings.Repeat("9", 100_000)
	m := NewPacmanManager(logrus.New())
	for name, tc := range map[string]struct {
		rows string
		list func() map[string]installedPkg
	}{
		"-Sl": {"core pmlong " + long + " [installed]\ncore jq 1.0 [installed]", m.parseInstalledFromSyncList},
		"-Q":  {"pmlong " + long + "\njq 1.0", m.fallbackParseInstalled},
		"-Qm": {"pmlong " + long + "\njq 1.0", m.getForeignPackages},
	} {
		t.Run(name, func(t *testing.T) {
			recordArgs(t, "pacman", "echo '"+tc.rows+"'\n")
			if got := slices.Sorted(maps.Keys(tc.list())); !slices.Equal(got, []string{"jq", "pmlong"}) {
				t.Errorf("got %q, want jq and pmlong", got)
			}
		})
	}
}
