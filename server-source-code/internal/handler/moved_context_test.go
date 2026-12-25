package handler

import (
	"context"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestOidcEntryFollowsTheContext(t *testing.T) {
	a := &hostctx.Entry{ID: "a", Host: "acme.example", DatabaseURL: "db-a"}
	next := map[string]*hostctx.Entry{
		"another context":  {ID: "b", Host: "acme.example", DatabaseURL: "db-b"},
		"another database": {ID: "a", Host: "acme.example", DatabaseURL: "db-b"},
	}
	readable := store.NewSettingsStore(pgtest.OpenEmpty(t))
	closed := pgtest.OpenEmpty(t)
	unreadable := store.NewSettingsStore(closed)
	closed.Close()
	for name, moved := range next {
		for state, settings := range map[string]*store.SettingsStore{"readable": readable, "unreadable": unreadable} {
			t.Run(name+" "+state, func(t *testing.T) {
				h := &OidcHandler{cfg: &config.Config{}, settings: settings, entries: map[string]*oidcContextEntry{a.Host: {
					resolved:        &config.ResolvedOidcConfig{IssuerURL: "https://idp-a.example"},
					configuredValid: true, expiresAt: time.Now().Add(time.Hour), identity: a.Identity(),
				}}}
				if got := h.oidcIssuerURL(hostctx.WithEntry(context.Background(), a)); got != "https://idp-a.example" {
					t.Fatalf("own context: issuer %q", got)
				}
				if e := h.entryFor(hostctx.WithEntry(context.Background(), moved)); e.configuredValid || e.resolved != nil {
					t.Fatal("the hostname's new context got the previous single sign-on settings")
				}
			})
		}
	}
}

func TestOidcProbeFollowsTheContext(t *testing.T) {
	h := &OidcHandler{probes: map[string]*providerProbe{"acme.example": {issuer: "https://idp", identity: "a", unreachable: true, expiresAt: time.Now().Add(time.Hour)}}}
	if h.cachedProbe("acme.example", "https://idp", "a") == nil || h.cachedProbe("acme.example", "https://idp", "b") != nil {
		t.Fatal("a probe result must belong to one context")
	}
}

func TestCloseContextClosesItsTerminals(t *testing.T) {
	c := NewTerminalConns()
	a, b := &hostctx.Entry{ID: "a", Host: "acme.example"}, &hostctx.Entry{ID: "b", Host: "acme.example"}
	closed := make(chan string, 2)
	c.add(hostctx.WithEntry(context.Background(), a), "u1", "s", func(string) { closed <- "a" })
	c.add(hostctx.WithEntry(context.Background(), b), "u1", "s", func(string) { closed <- "b" })
	c.CloseContext(a, "moved")
	select {
	case got := <-closed:
		if got != "a" {
			t.Fatalf("closed %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal was not closed")
	}
	select {
	case got := <-closed:
		t.Fatalf("also closed %q", got)
	case <-time.After(50 * time.Millisecond):
	}
}
