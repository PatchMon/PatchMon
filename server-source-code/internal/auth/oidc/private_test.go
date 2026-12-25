package oidc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
)

func TestDiscoveryObeysTheDeploymentSwitch(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	connect := func() error {
		c, err := NewClient(context.Background(), Config{IssuerURL: srv.URL, ClientID: "id"})
		if err != nil {
			t.Fatal(err)
		}
		return c.connect(context.Background())
	}
	if err := connect(); errors.Is(err, netguard.ErrBlockedAddress) || calls != 1 {
		t.Fatalf("default: %v after %d calls", err, calls)
	}
	srv.CloseClientConnections()
	netguard.SetBlockPrivate(true)
	defer netguard.SetBlockPrivate(false)
	if err := connect(); !errors.Is(err, netguard.ErrBlockedAddress) || calls != 1 {
		t.Fatalf("blocked: %v after %d calls", err, calls)
	}
}
