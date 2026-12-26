package context

import (
	"bytes"
	stdctx "context"
	"log/slog"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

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
	main := WithMain(bg, &Workspaces{})
	for _, tc := range []struct {
		name              string
		workspaces, multi bool
		mode              Mode
		bare, entry       Kind
	}{
		{"plain", false, false, ModePlain, KindPlain, KindCloud},
		{"cloud", false, true, ModeCloud, KindCloud, KindCloud},
		{"workspaces", true, true, ModeWorkspaces, KindWorkspace, KindWorkspace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setProcess(t, tc.workspaces, tc.multi)
			if ProcessMode() != tc.mode || KindOf(bg) != tc.bare || KindOf(entry) != tc.entry || KindOf(main) != KindMain {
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

	if got := TenantKey(WithMain(stdctx.Background(), &Workspaces{}), "lockout:u"); got != "lockout:u" || log.Len() != 0 {
		t.Fatalf("main: key %q, log %s", got, log.String())
	}
	if got := TenantKey(stdctx.Background(), "lockout:u"); got != "lockout:u" || !strings.Contains(log.String(), "unprefixed context key") {
		t.Fatalf("no mark: key %q, log %s", got, log.String())
	}
}

func TestNormalDB(t *testing.T) {
	bg := stdctx.Background()
	main, client, other := &database.DB{}, &database.DB{}, &database.DB{}
	ws := &Workspaces{}
	workspaces := &PoolCache{registry: &Registry{workspaces: ws}}
	cloud := &PoolCache{registry: &Registry{}}
	asClient := WithDB(WithMain(bg, ws), client)
	inWorkspace := WithDB(WithEntry(bg, &Entry{Host: "acme.example.test"}), other)
	for _, tc := range []struct {
		name string
		pc   *PoolCache
		ctx  stdctx.Context
		want *database.DB
	}{
		{"plain, client user", nil, WithDB(bg, client), main},
		{"main, client user", workspaces, asClient, main},
		{"workspace", workspaces, inWorkspace, other},
		{"no context", workspaces, bg, main},
		{"cloud", cloud, WithDB(bg, other), other},
		{"cloud without a header", cloud, bg, main},
	} {
		if got := NormalDB(main, tc.pc).DB(tc.ctx); got != tc.want {
			t.Errorf("%s: wrong database", tc.name)
		}
	}
}
