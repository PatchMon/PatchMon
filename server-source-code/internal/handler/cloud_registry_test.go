package handler

import (
	"context"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

// TestScanJobsWithACloudRegistry pins which queued scan PatchMon Cloud shows in which context.
func TestScanJobsWithACloudRegistry(t *testing.T) {
	bg := context.Background()
	ctx1 := hostctx.WithEntry(bg, &hostctx.Entry{ID: "c1", Host: "ctx1.example.test", DatabaseURL: "x"})
	for _, tc := range []struct {
		name, payload string
		ctx           context.Context
		want          bool
	}{
		{"its own", "ctx1.example.test", ctx1, true},
		{"its own, other case", "CTX1.example.test", ctx1, true},
		{"another context's", "ctx2.example.test", ctx1, false},
		{"the default context's", "", ctx1, false},
	} {
		if got := payloadHostIsHere(tc.ctx, tc.payload); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
