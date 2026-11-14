package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestUpdateProfileWritesOnlyProfileColumns(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	u := seedUser(t, s, "admin", true)
	if _, err := d.Exec(ctx, `UPDATE users SET is_active = false, role = 'user' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	first := "First"
	if err := s.UpdateProfile(ctx, u.ID, ProfileChanges{Username: strp(u.Username + "x"), Email: strp("new-" + u.Email), SetFirstName: true, FirstName: &first, SetLastName: true}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.IsActive || got.Role != "user" {
		t.Fatalf("is_active=%v role=%q, want false/user", got.IsActive, got.Role)
	}
	if got.Username != u.Username+"x" || got.Email != "new-"+u.Email || got.FirstName == nil || *got.FirstName != first || got.LastName != nil {
		t.Fatalf("profile columns not written: %+v", got)
	}
}

func TestUpdateProfileRefusesOidcLinkedUser(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	u := seedUser(t, s, "user", true)
	if _, err := d.Exec(ctx, `UPDATE users SET oidc_sub = $2 WHERE id = $1`, u.ID, "sub-"+u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateProfile(ctx, u.ID, ProfileChanges{Username: strp("changed" + u.Username)}); !errors.Is(err, ErrProfileManagedByOidc) {
		t.Fatalf("err = %v, want ErrProfileManagedByOidc", err)
	}
	got, err := s.GetByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Username != u.Username {
		t.Fatalf("username changed to %q", got.Username)
	}
}

func TestUpdateProfileMapsUniqueViolation(t *testing.T) {
	ctx := context.Background()
	s := NewUsersStore(pgtest.Open(t))
	a := seedUser(t, s, "user", true)
	b := seedUser(t, s, "user", true)
	for _, ch := range []ProfileChanges{{Username: strp(a.Username)}, {Email: strp(a.Email)}} {
		if err := s.UpdateProfile(ctx, b.ID, ch); !errors.Is(err, ErrUsernameOrEmailTaken) {
			t.Fatalf("%+v: err = %v, want ErrUsernameOrEmailTaken", ch, err)
		}
	}
}

func TestUpdateProfileMissingUser(t *testing.T) {
	s := NewUsersStore(pgtest.Open(t))
	if err := s.UpdateProfile(context.Background(), uuid.New().String(), ProfileChanges{Username: strp("nobody")}); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("err = %v, want ErrUserNotFound", err)
	}
}

func TestUpdateOidcProfileKeepRoleLeavesRole(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	u := seedUser(t, s, "admin", true)
	if _, err := d.Exec(ctx, `UPDATE users SET role = 'user' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	given := "Given"
	if err := s.UpdateOidcProfileKeepRole(ctx, u.ID, time.Now(), nil, &given, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "user" || got.FirstName == nil || *got.FirstName != given || got.LastLogin == nil {
		t.Fatalf("role=%q first_name=%v last_login=%v", got.Role, got.FirstName, got.LastLogin)
	}
}
