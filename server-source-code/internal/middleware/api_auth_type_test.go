package middleware

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestApiAuthForIntegrationNeedsARegisteredType(t *testing.T) {
	for _, typ := range []string{store.IntegrationTypeAPI, store.IntegrationTypeGetHomepage} {
		ApiAuthForIntegration(nil, typ, nil)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("an unregistered type was accepted, so its tokens could enrol hosts")
		}
	}()
	ApiAuthForIntegration(nil, "new-integration", nil)
}
