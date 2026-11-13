package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"patchmon-agent/internal/procgroup"
	"patchmon-agent/internal/vulninv"
	"patchmon-agent/pkg/models"
)

func TestUploadsAreRefusedWhileTheAgentStops(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)

	prev := agentStopping
	agentStopping = func() bool { return true }
	t.Cleanup(func() { agentStopping = prev })

	if _, err := c.SendComplianceData(context.Background(), &models.CompliancePayload{}); !errors.Is(err, procgroup.ErrStopping) {
		t.Fatalf("compliance upload: %v, want ErrStopping", err)
	}
	if err := c.SendVulnInventory(context.Background(), &vulninv.Inventory{}); !errors.Is(err, procgroup.ErrStopping) {
		t.Fatalf("vuln upload: %v, want ErrStopping", err)
	}
	if _, err := c.SendUpdate(context.Background(), &models.ReportPayload{}); !errors.Is(err, procgroup.ErrStopping) {
		t.Fatalf("report upload: %v, want ErrStopping", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("server received %d uploads while the agent was stopping", n)
	}

	agentStopping = func() bool { return false }
	if err := c.SendVulnInventory(context.Background(), &vulninv.Inventory{}); err != nil {
		t.Fatalf("vuln upload when not stopping: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatal("upload did not reach the server when not stopping")
	}
}
