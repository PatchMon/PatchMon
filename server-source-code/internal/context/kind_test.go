package context

import (
	"bytes"
	stdctx "context"
	"log/slog"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// noEngine marks main; nothing asks it anything.
type noEngine struct{ Workspaces }

func setProcess(t *testing.T, workspaces, multi bool) {
	t.Helper()
	w, m := workspacesProcess.Load(), multiContext.Load()
	t.Cleanup(func() { workspacesProcess.Store(w); multiContext.Store(m) })
	workspacesProcess.Store(workspaces)
	multiContext.Store(multi)
}

func TestKindOfPerProcess(t *testing.T) {
	bg := stdctx.Background()
	entry := WithEntry(bg, &Entry{ID: "c", Host: "ctx1.example.test"})
	main := WithMain(bg, &noEngine{})
	for _, tc := range []struct {
		name              string
		workspaces, multi bool
		mode              Mode
		bare, entry, main Kind
	}{
		{"plain", false, false, ModePlain, KindPlain, KindCloud, KindPlain},
		{"cloud", false, true, ModeCloud, KindCloud, KindCloud, KindCloud},
		{"workspaces", true, true, ModeWorkspaces, KindWorkspace, KindWorkspace, KindMain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setProcess(t, tc.workspaces, tc.multi)
			if ProcessMode() != tc.mode || KindOf(bg) != tc.bare || KindOf(entry) != tc.entry || KindOf(main) != tc.main {
				t.Fatalf("mode %v bare %v entry %v main %v", ProcessMode(), KindOf(bg), KindOf(entry), KindOf(main))
			}
		})
	}
	for k, want := range map[Kind]bool{KindPlain: true, KindMain: true, KindCloud: false, KindWorkspace: false, 0: false} {
		if k.RunsInstall() != want {
			t.Errorf("%v runs the install: %v", k, !want)
		}
	}
}

func TestOnlyAMissingMarkWarns(t *testing.T) {
	setProcess(t, true, true)
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	if got := TenantKey(WithMain(stdctx.Background(), &noEngine{}), "lockout:u"); got != "lockout:u" || log.Len() != 0 {
		t.Fatalf("main: key %q, log %s", got, log.String())
	}
	if got := TenantKey(stdctx.Background(), "lockout:u"); got != "lockout:u" || !strings.Contains(log.String(), "unprefixed context key") {
		t.Fatalf("no mark: key %q, log %s", got, log.String())
	}
}

func TestNormalDB(t *testing.T) {
	setProcess(t, true, true)
	bg := stdctx.Background()
	main, client, other := &database.DB{}, &database.DB{}, &database.DB{}
	ws := &noEngine{}
	for _, tc := range []struct {
		name string
		ctx  stdctx.Context
		want *database.DB
	}{
		{"main, client user", WithDB(WithMain(bg, ws), client), main},
		{"workspace", WithDB(WithEntry(bg, &Entry{Host: "acme.example.test"}), other), other},
		{"no context", bg, main},
	} {
		if got := NormalDB(main).DB(tc.ctx); got != tc.want {
			t.Errorf("%s: wrong database", tc.name)
		}
	}
}

func TestANilEngineIsNeverMain(t *testing.T) {
	var none *noEngine
	marked := WithMain(stdctx.Background(), none)
	for _, multi := range []bool{false, true} {
		setProcess(t, false, multi)
		want := map[bool]Kind{false: KindPlain, true: KindCloud}[multi]
		if got := KindOf(marked); got != want || got == KindMain || mainWorkspaces(marked) != nil {
			t.Errorf("cloud %v: %v, want %v", multi, got, want)
		}
		if WorkspaceInOrigins(marked, "https://acme.example.test") != "" || PayloadHost(marked, "patch.example.test") != "patch.example.test" {
			t.Errorf("cloud %v: a nil engine was asked", multi)
		}
	}
}
