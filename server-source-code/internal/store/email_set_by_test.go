package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func emailSetBy(t *testing.T, s *UsersStore, id string) string {
	t.Helper()
	u, err := s.GetByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return strOrEmpty(u.EmailSetBy)
}

func TestWhoSetTheEmailOfANewUser(t *testing.T) {
	ctx := context.Background()
	fresh := func() *models.User {
		id := uuid.NewString()
		return &models.User{ID: id, Username: "u" + id, Email: id + "@example.com", Role: "user", IsActive: true}
	}
	for name, tc := range map[string]struct {
		create func(*UsersStore, *models.User) error
		want   string
	}{
		"sign-up":         {func(s *UsersStore, u *models.User) error { return s.Create(ctx, u) }, EmailSetBySelf},
		"first-run setup": {func(s *UsersStore, u *models.User) error { return s.CreateFirstAdmin(ctx, u, AuditEntry{Event: "x"}) }, EmailSetBySelf},
		"portal hand-off": {func(s *UsersStore, u *models.User) error {
			return s.CreateFirstPortalUser(ctx, u, "contact:1", AuditEntry{Event: "x"})
		}, EmailSetByPortal},
		"SSO": {func(s *UsersStore, u *models.User) error { return s.CreateOidcUser(ctx, u, "sub", "idp", nil) }, EmailSetBySelf},
		"first user, SSO": {func(s *UsersStore, u *models.User) error {
			return s.CreateFirstOidcUser(ctx, u, "sub", "idp", nil, AuditEntry{Event: "x"})
		}, EmailSetBySelf},
		"SSO, verified": {func(s *UsersStore, u *models.User) error {
			v := EmailSetBySSOVerified
			u.EmailSetBy = &v
			return s.CreateOidcUser(ctx, u, "sub", "idp", nil)
		}, EmailSetBySSOVerified},
		"Discord": {func(s *UsersStore, u *models.User) error {
			d := "7"
			return s.CreateDiscordUser(ctx, u.ID, u.Username, u.Email, "user", &d, &d, nil, time.Now())
		}, EmailSetBySelf},
		"by administrator": {func(s *UsersStore, u *models.User) error {
			return s.CreateByAdmin(ctx, u, signedIn(ctx, s, seedUser(t, s, "superadmin", true)))
		}, EmailSetByAdmin},
	} {
		s := NewUsersStore(pgtest.OpenEmpty(t))
		u := fresh()
		if err := tc.create(s, u); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := emailSetBy(t, s, u.ID); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestOnlyARealChangeSaysWhoSetTheEmail(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	boss := seedUser(t, s, "superadmin", true)
	caller := signedIn(ctx, s, boss)
	str := func(v string) *string { return &v }
	const mail = "Ana@example.com"
	edit := func(id string, ch AdminUserChanges) error {
		u, err := s.GetByID(ctx, id)
		if err != nil {
			return err
		}
		_, _, err = s.ApplyAdminEdit(ctx, id, AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, caller, ch)
		return err
	}
	login := func(verified string) func(string) error {
		return func(id string) error {
			_, err := s.RecordOidcLoginKeepRole(ctx, id, OidcLoginProfile{VerifiedEmail: verified})
			return err
		}
	}
	sync := func(verified string) func(string) error {
		return func(id string) error {
			_, err := s.ApplyOidcRoleSync(ctx, id, OidcLoginProfile{VerifiedEmail: verified}, "admin", AuditEntry{Event: "x"})
			return err
		}
	}
	for name, tc := range map[string]struct {
		change func(id string) error
		want   string
	}{
		"administrator changes it":           {func(id string) error { return edit(id, AdminUserChanges{Email: str("new@example.com")}) }, EmailSetByAdmin},
		"administrator changes letter case":  {func(id string) error { return edit(id, AdminUserChanges{Email: str("ana@EXAMPLE.com")}) }, "kept"},
		"administrator sends it with a role": {func(id string) error { return edit(id, AdminUserChanges{Email: str(mail), Role: str("admin")}) }, "kept"},
		"administrator changes a role":       {func(id string) error { return edit(id, AdminUserChanges{Role: str("admin")}) }, "kept"},
		"user changes it":                    {func(id string) error { return s.UpdateProfile(ctx, id, ProfileChanges{Email: str("new@example.com")}) }, EmailSetBySelf},
		"user saves the profile": {func(id string) error {
			return s.UpdateProfile(ctx, id, ProfileChanges{Email: str("ana@example.com"), Username: str("ana2")})
		}, "kept"},
		"user changes the name": {func(id string) error {
			return s.UpdateProfile(ctx, id, ProfileChanges{SetFirstName: true, FirstName: str("Ana")})
		}, "kept"},
		"SSO, verified":                  {login("ana@example.com"), EmailSetBySSOVerified},
		"SSO, not verified":              {login(""), "kept"},
		"SSO, another verified email":    {login("other@example.com"), "kept"},
		"SSO with roles, verified":       {sync("ana@example.com"), EmailSetBySSOVerified},
		"SSO with roles, not verified":   {sync(""), "kept"},
		"portal or SSO sign-in recorded": {func(id string) error { _, err := s.RecordOidcLoginKeepRole(ctx, id, OidcLoginProfile{}); return err }, "kept"},
	} {
		for _, before := range []string{EmailSetByAdmin, EmailSetBySelf, ""} {
			u := &models.User{ID: uuid.NewString(), Username: "ana", Email: mail, Role: "user", IsActive: true}
			if err := s.Create(ctx, u); err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(ctx, `UPDATE users SET email_set_by = NULLIF($2, '') WHERE id = $1`, u.ID, before); err != nil {
				t.Fatal(err)
			}
			if err := tc.change(u.ID); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			want := tc.want
			if want == "kept" {
				want = before
			}
			if got := emailSetBy(t, s, u.ID); got != want {
				t.Errorf("%s, was %q: %q, want %q", name, before, got, want)
			}
			if _, err := d.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := d.Exec(ctx, `UPDATE users SET email_set_by = 'admin' WHERE id = $1`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if err := edit(boss.ID, AdminUserChanges{Email: str("boss2@example.com")}); err != nil {
		t.Fatal(err)
	}
	if got := emailSetBy(t, s, boss.ID); got != EmailSetBySelf {
		t.Errorf("an administrator's own email: %q", got)
	}
}

func TestConfirmEmail(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	boss := seedUser(t, s, "superadmin", true)
	caller := signedIn(ctx, s, boss)
	confirm := func(u *models.User, email string, caller CallerExpect) error {
		return s.ConfirmEmail(ctx, u.ID, email, AdminAct{Expect: AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, Caller: caller}, AuditEntry{Event: "user_email_confirmed", ActorUserID: boss.ID, TargetUserID: u.ID, Success: true})
	}
	old := func(set string) *models.User {
		u := seedUser(t, s, "user", true)
		if _, err := d.Exec(ctx, `UPDATE users SET email_set_by = NULLIF($2, '') WHERE id = $1`, u.ID, set); err != nil {
			t.Fatal(err)
		}
		return u
	}
	u := old("")
	if err := confirm(u, "other@example.com", caller); !errors.Is(err, ErrUserChanged) || emailSetBy(t, s, u.ID) != "" {
		t.Errorf("another address: %v", err)
	}
	gone := caller
	gone.SessionID = uuid.NewString()
	if err := confirm(u, u.Email, gone); !errors.Is(err, ErrCallerChanged) || emailSetBy(t, s, u.ID) != "" {
		t.Errorf("without a live session: %v", err)
	}
	if err := confirm(u, u.Email, caller); err != nil || emailSetBy(t, s, u.ID) != EmailSetByAdmin {
		t.Errorf("confirm: %v", err)
	}
	if set := old(EmailSetBySelf); !errors.Is(confirm(set, set.Email, caller), ErrUserChanged) || emailSetBy(t, s, set.ID) != EmailSetBySelf {
		t.Error("an email somebody set themselves was confirmed")
	}
	if _, err := d.Exec(ctx, `UPDATE users SET email_set_by = NULL WHERE id = $1`, boss.ID); err != nil {
		t.Fatal(err)
	}
	if err := confirm(boss, boss.Email, caller); !errors.Is(err, ErrCallerChanged) || emailSetBy(t, s, boss.ID) != "" {
		t.Errorf("an administrator's own email: %v", err)
	}
	var audits int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event = 'user_email_confirmed'`).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("%d audit rows, %v", audits, err)
	}
}
