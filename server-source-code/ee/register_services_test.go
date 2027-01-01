package ee

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/ee/vuln"
)

func TestCVEServiceURLIsTheOneInUse(t *testing.T) {
	for set, want := range map[string]string{"": "https://api.cve.ms", " https://cve.example.test/ ": "https://cve.example.test"} {
		t.Setenv("CVEAPI_URL", set)
		if got := vuln.ServiceURL(); got != want {
			t.Errorf("CVEAPI_URL=%q: got %q, want %q", set, got, want)
		}
	}
}
