package handler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type settingsRow struct{ on bool }

func (r settingsRow) Scan(dest ...any) error {
	for _, d := range dest {
		if b, ok := d.(*bool); ok {
			*b = r.on
		}
	}
	return nil
}

type settingsTX struct{ on bool }

func (settingsTX) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected exec")
}

func (settingsTX) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, errors.New("unexpected query")
}

func (s settingsTX) QueryRow(context.Context, string, ...interface{}) pgx.Row { return settingsRow(s) }

type dbByHost map[string]*database.DB

func (d dbByHost) DB(ctx context.Context) *database.DB { return d[hostctx.TenantHostKey(ctx)] }

type localAuthByHost map[string]struct {
	off      bool
	fallback string
}

func (l localAuthByHost) LocalAuthDecision(ctx context.Context) (bool, string) {
	v := l[hostctx.TenantHostKey(ctx)]
	return v.off, v.fallback
}

func (l localAuthByHost) LocalAuthConfiguredOff(ctx context.Context) bool {
	off, fallback := l.LocalAuthDecision(ctx)
	return off || fallback != ""
}

func reminderContext(slug, host string) context.Context {
	return hostctx.WithEntry(context.Background(), &hostctx.Entry{Slug: slug, Host: host})
}

func TestBackupPasswordReminderConditions(t *testing.T) {
	const host = "acme.example.test"
	cloud := config.Config{PortalHandoffPublicKeys: "k1=x", PortalHandoffIssuer: "https://portal.example.test", PortalHandoffURL: "https://portal.example.test/sign-in"}
	portalOn := &database.DB{Queries: db.New(settingsTX{on: true})}
	str := func(s string) *string { return &s }

	type setup struct {
		ctx  context.Context
		cfg  config.Config
		db   *database.DB
		auth localAuthByHost
		user models.User
	}
	cases := []struct {
		name   string
		change func(*setup)
		want   bool
	}{
		{"every condition holds", func(*setup) {}, true},
		{"two-factor authentication makes no difference", func(s *setup) { s.user.TfaEnabled = true }, true},
		{"unrelated preferences make no difference", func(s *setup) { s.user.UIPreferences = models.JSON(`{"ui_style":"classic"}`) }, true},
		{"self-hosted: no context entry", func(s *setup) { s.ctx = context.Background() }, false},
		{"self-hosted: no portal configured", func(s *setup) { s.cfg = config.Config{} }, false},
		{"not linked to the client portal", func(s *setup) { s.user.PortalSubject = nil }, false},
		{"has a password", func(s *setup) { s.user.PasswordHash = str("hash") }, false},
		{"signs in with OIDC", func(s *setup) { s.user.OidcSub = str("idp|1") }, false},
		{"has an OIDC provider", func(s *setup) { s.user.OidcProvider = str("https://idp.example.test") }, false},
		{"signs in with Discord", func(s *setup) { s.user.DiscordID = str("42") }, false},
		{"password sign-in is off", func(s *setup) { s.auth = localAuthByHost{host: {off: true}} }, false},
		{"password sign-in is only a fallback", func(s *setup) { s.auth = localAuthByHost{host: {fallback: "unreachable"}} }, false},
		{"password sign-in is off in the environment", func(s *setup) { s.cfg.OidcEnabled, s.cfg.OidcDisableLocalAuth = true, true }, false},
		{"client portal sign-in is off", func(s *setup) { s.db = &database.DB{Queries: db.New(settingsTX{})} }, false},
		{"client portal sign-in is off, superadmin", func(s *setup) {
			s.db, s.user.Role = &database.DB{Queries: db.New(settingsTX{})}, "superadmin"
		}, true},
		{"client portal and password sign-in are off, superadmin", func(s *setup) {
			s.db, s.user.Role, s.auth = &database.DB{Queries: db.New(settingsTX{})}, "superadmin", localAuthByHost{host: {off: true}}
		}, false},
		{"dismissed", func(s *setup) { s.user.UIPreferences = models.JSON(`{"backup_password_reminder_dismissed":true}`) }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := setup{ctx: reminderContext("acme", host), cfg: cloud, db: portalOn, auth: localAuthByHost{}, user: models.User{ID: "u1", PortalSubject: str("contact:1")}}
			tc.change(&s)
			h := (&AuthHandler{cfg: &s.cfg, settings: store.NewSettingsStore(s.db)}).WithLocalAuthPolicy(s.auth)
			if got := h.buildUserResponse(s.ctx, &s.user)["show_backup_password_reminder"]; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBackupPasswordReminderHiddenWhenTheCheckFails(t *testing.T) {
	sub := "contact:private-subject"
	var logs bytes.Buffer
	h := &AuthHandler{
		cfg:      &config.Config{PortalHandoffPublicKeys: "k1=x", PortalHandoffIssuer: "https://portal.example.test", PortalHandoffURL: "https://portal.example.test/sign-in"},
		settings: store.NewSettingsStore(pgtest.Failing(errors.New("connection refused"))),
		log:      slog.New(slog.NewTextHandler(&logs, nil)),
	}
	u := &models.User{ID: "u1", Email: "owner@example.test", PortalSubject: &sub}
	if h.showBackupPasswordReminder(reminderContext("acme", "acme.example.test"), u) {
		t.Fatal("shown although the settings could not be read")
	}
	if out := logs.String(); !strings.Contains(out, "settings read failed") || strings.Contains(out, sub) || strings.Contains(out, u.Email) {
		t.Fatalf("log: %s", out)
	}
}

func TestBackupPasswordReminderFollowsTheCallingContext(t *testing.T) {
	on := &database.DB{Queries: db.New(settingsTX{on: true})}
	h := (&AuthHandler{
		cfg:      &config.Config{PortalHandoffPublicKeys: "k1=x", PortalHandoffIssuer: "https://portal.example.test", PortalHandoffURL: "https://portal.example.test/sign-in"},
		settings: store.NewSettingsStore(dbByHost{"a.example.test": on, "b.example.test": on, "c.example.test": {Queries: db.New(settingsTX{})}}),
	}).WithLocalAuthPolicy(localAuthByHost{"b.example.test": {off: true}})
	sub := "contact:1"
	u := &models.User{ID: "u1", PortalSubject: &sub}
	for host, want := range map[string]bool{"a.example.test": true, "b.example.test": false, "c.example.test": false} {
		if got := h.showBackupPasswordReminder(reminderContext(host[:1], host), u); got != want {
			t.Errorf("%s: got %v, want %v", host, got, want)
		}
	}
}

func TestBackupPasswordReminderNeverProbesTheProvider(t *testing.T) {
	const host = "acme.example.test"
	var hits atomic.Int32
	release := make(chan struct{})
	idp := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
		<-release
	}))
	t.Cleanup(idp.Close)
	t.Cleanup(func() { close(release) })
	sub := "contact:1"
	u := &models.User{ID: "u1", PortalSubject: &sub}
	for _, fallback := range []bool{false, true} {
		oh := newProbeHandler(t, idp.URL, fallback, host)
		h := (&AuthHandler{
			cfg:      &config.Config{PortalHandoffPublicKeys: "k1=x", PortalHandoffIssuer: "https://portal.example.test", PortalHandoffURL: "https://portal.example.test/sign-in"},
			settings: store.NewSettingsStore(&database.DB{Queries: db.New(settingsTX{on: true})}),
		}).WithLocalAuthPolicy(oh)
		if h.showBackupPasswordReminder(reminderContext("acme", host), u) {
			t.Errorf("fallback %v: shown while password sign-in is off", fallback)
		}
		oh.entries[host].resolved.DisableLocalAuth = false
		if !h.showBackupPasswordReminder(reminderContext("acme", host), u) {
			t.Errorf("fallback %v: hidden while password sign-in is on", fallback)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("provider contacted %d times", n)
	}
}

func TestBackupPasswordReminderIsNotInResponsesAboutOtherUsers(t *testing.T) {
	sub := "contact:1"
	u := &models.User{ID: "u1", PortalSubject: &sub}
	if _, ok := userToResponse(u, nil)["show_backup_password_reminder"]; ok {
		t.Fatal("userToResponse carries the reminder")
	}
}

func TestBackupPasswordReminderDismissalIsAPreference(t *testing.T) {
	yes := true
	req := &preferencesUpdate{BackupPasswordReminderDismissed: &yes}
	if msg := validatePreferencesUpdate(req); msg != "" {
		t.Fatal(msg)
	}
	patch, err := uiPreferencesPatch(req)
	if err != nil || string(patch) != `{"backup_password_reminder_dismissed":true}` {
		t.Fatalf("%s %v", patch, err)
	}
}
