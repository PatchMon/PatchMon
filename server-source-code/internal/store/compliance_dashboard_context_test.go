package store

import (
	"context"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestDashboardCacheFollowsTheContext(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	a := &hostctx.Entry{ID: "a", Host: "moved-dashboard.example", DatabaseURL: "db-a"}
	b := &hostctx.Entry{ID: "b", Host: "moved-dashboard.example", DatabaseURL: "db-b"}
	mine := &ComplianceDashboard{}
	dashboardCacheMu.Lock()
	dashboardCache[a.Host] = dashboardCacheEntry{data: mine, exp: time.Now().Add(time.Hour), identity: a.Identity()}
	dashboardCacheMu.Unlock()
	s := NewComplianceStore(d)
	if got, err := s.GetDashboard(hostctx.WithEntry(context.Background(), a), nil); err != nil || got != mine {
		t.Fatalf("own context: %p, %v", got, err)
	}
	if got, err := s.GetDashboard(hostctx.WithEntry(context.Background(), b), nil); err != nil || got == mine {
		t.Fatalf("the hostname's new context got the previous dashboard (err %v)", err)
	}
}
