package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestSettingsNameSignedInLinksOnlyWhereTheyWork(t *testing.T) {
	in := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "a.example.test"})
	on := &config.Config{AccountLink: "on", AccountLinkPortalLinks: "on"}
	for name, tc := range map[string]struct {
		cfg  *config.Config
		ctx  context.Context
		want bool
	}{
		"on":               {on, in, true},
		"self-hosted":      {on, context.Background(), false},
		"switched off":     {&config.Config{AccountLink: "on"}, in, false},
		"account link off": {&config.Config{AccountLinkPortalLinks: "on"}, in, false},
		"no config":        {nil, in, false},
	} {
		got := addPortalLinks(tc.cfg, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(tc.ctx), map[string]interface{}{"a": 1})
		if _, there := got["portal_links"]; there != tc.want || got["a"] != 1 {
			t.Errorf("%s: %v", name, got)
		}
	}
	t.Cleanup(hostctx.EnableWorkspaces())
	if got := addPortalLinks(on, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(in), map[string]interface{}{}); len(got) != 0 {
		t.Errorf("in a workspace: %v", got)
	}
	rec := httptest.NewRecorder()
	NewAccountLinkHandler(nil, nil, nil, nil, nil, nil, nil, false, nil).Status(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(in))
	if rec.Code != http.StatusNotFound {
		t.Errorf("account link in a workspace: %d", rec.Code)
	}
}
