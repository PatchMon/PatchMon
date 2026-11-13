package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func caseVariants(base string, n int) []string {
	out := make([]string, 0, n)
	for mask := 0; len(out) < n; mask++ {
		var b strings.Builder
		for i, r := range base {
			if mask&(1<<i) != 0 {
				b.WriteString(strings.ToUpper(string(r)))
			} else {
				b.WriteRune(r)
			}
		}
		out = append(out, b.String())
	}
	return out
}

func raceCreate(t *testing.T, s *UsersStore, users []*models.User) (wins int, violations map[string]int) {
	t.Helper()
	violations = map[string]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, u := range users {
		wg.Add(1)
		go func(u *models.User) {
			defer wg.Done()
			<-start
			err := s.Create(context.Background(), u)
			mu.Lock()
			defer mu.Unlock()
			var pgErr *pgconn.PgError
			switch {
			case err == nil:
				wins++
			case errors.As(err, &pgErr) && pgErr.Code == "23505":
				violations[pgErr.ConstraintName]++
			default:
				t.Errorf("create %q/%q: unexpected error %v", u.Username, u.Email, err)
			}
		}(u)
	}
	close(start)
	wg.Wait()
	return wins, violations
}

func TestUsersCaseInsensitiveUniqueUnderConcurrency(t *testing.T) {
	const n = 24
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	ctx := context.Background()

	t.Run("username", func(t *testing.T) {
		var users []*models.User
		for i, name := range caseVariants("racename", n) {
			users = append(users, &models.User{Username: name, Email: fmt.Sprintf("u%d@example.com", i), Role: "user", IsActive: true})
		}
		wins, v := raceCreate(t, s, users)
		if wins != 1 || v["users_username_lower_key"] != n-1 || len(v) != 1 {
			t.Fatalf("wins = %d, violations = %v; want 1 win and %d on users_username_lower_key", wins, v, n-1)
		}
		var rows int
		if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(username) = 'racename'`).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("rows = %d, err = %v; want 1", rows, err)
		}
	})

	t.Run("email", func(t *testing.T) {
		var users []*models.User
		for i, local := range caseVariants("racemail", n) {
			users = append(users, &models.User{Username: fmt.Sprintf("emailrace%d", i), Email: local + "@Example.com", Role: "user", IsActive: true})
		}
		wins, v := raceCreate(t, s, users)
		if wins != 1 || v["users_email_lower_key"] != n-1 || len(v) != 1 {
			t.Fatalf("wins = %d, violations = %v; want 1 win and %d on users_email_lower_key", wins, v, n-1)
		}
		var rows int
		if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(email) = 'racemail@example.com'`).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("rows = %d, err = %v; want 1", rows, err)
		}
	})

	t.Run("update", func(t *testing.T) {
		a := &models.User{Username: "Alice", Email: "alice@example.com", Role: "user", IsActive: true}
		b := &models.User{Username: "bob", Email: "bob@example.com", Role: "user", IsActive: true}
		for _, u := range []*models.User{a, b} {
			if err := s.Create(ctx, u); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range []struct{ username, email, constraint string }{
			{"aLICE", "bob@example.com", "users_username_lower_key"},
			{"bob", "ALICE@example.com", "users_email_lower_key"},
		} {
			_, err := s.db.DB(ctx).Queries.UpdateUserProfile(ctx, db.UpdateUserProfileParams{Username: &tc.username, Email: &tc.email, ID: b.ID})
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != tc.constraint {
				t.Errorf("update to %q/%q: err = %v, want 23505 on %s", tc.username, tc.email, err, tc.constraint)
			}
			if err := s.UpdateProfile(ctx, b.ID, ProfileChanges{Username: &tc.username, Email: &tc.email}); !errors.Is(err, ErrUsernameOrEmailTaken) {
				t.Errorf("profile update to %q/%q: err = %v, want ErrUsernameOrEmailTaken", tc.username, tc.email, err)
			}
		}
		name, email := "BOB", "Bob@Example.com"
		if err := s.UpdateProfile(ctx, b.ID, ProfileChanges{Username: &name, Email: &email}); err != nil {
			t.Errorf("changing only the case of a user's own username and email: %v", err)
		}
	})

	t.Run("cross column race", func(t *testing.T) {
		const id = "crossid@example.com"
		var users []*models.User
		for i, v := range caseVariants(id, n) {
			u := &models.User{Username: fmt.Sprintf("cxuser%d", i), Email: v, Role: "user", IsActive: true}
			if i%2 == 0 {
				u.Username, u.Email = v, fmt.Sprintf("cx%d@other.test", i)
			}
			users = append(users, u)
		}
		wins, v := raceCreate(t, s, users)
		lost := 0
		for name, c := range v {
			if !userIdentityConstraints[name] {
				t.Errorf("violation on unexpected constraint %q", name)
			}
			lost += c
		}
		if wins != 1 || lost != n-1 {
			t.Fatalf("wins = %d, violations = %v; want 1 win and %d identity violations", wins, v, n-1)
		}
		var rows int
		if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM users WHERE LOWER(username) = $1 OR LOWER(email) = $1`, id).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("rows = %d, err = %v; want 1", rows, err)
		}

		for i := range 40 {
			x := fmt.Sprintf("pair%d@example.com", i)
			pair := []*models.User{
				{Username: strings.ToUpper(x), Email: fmt.Sprintf("pair%d-own@example.com", i), Role: "user", IsActive: true},
				{Username: fmt.Sprintf("pairuser%d", i), Email: x, Role: "user", IsActive: true},
			}
			wins, v := raceCreate(t, s, pair)
			if wins != 1 || v["user_identifiers_pkey"] != 1 {
				t.Fatalf("pair %d: wins = %d, violations = %v; want 1 win and 1 on user_identifiers_pkey", i, wins, v)
			}
		}
	})

	t.Run("identifiers follow the row", func(t *testing.T) {
		owner := &models.User{Username: "Carol@Example.com", Email: "carol@example.com", Role: "user", IsActive: true}
		if err := s.Create(ctx, owner); err != nil {
			t.Fatalf("username equal to the user's own email: %v", err)
		}
		other := &models.User{Username: "dan", Email: "dan@example.com", Role: "user", IsActive: true}
		if err := s.Create(ctx, other); err != nil {
			t.Fatal(err)
		}
		identifiers := func(u *models.User) []string {
			t.Helper()
			rows, err := d.Raw(ctx, `SELECT identifier FROM user_identifiers WHERE user_id = $1 ORDER BY 1`, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var out []string
			for rows.Next() {
				var v string
				if err := rows.Scan(&v); err != nil {
					t.Fatal(err)
				}
				out = append(out, v)
			}
			return out
		}
		rename := func(u *models.User) error {
			_, err := s.db.DB(ctx).Queries.UpdateUserProfile(ctx, db.UpdateUserProfileParams{Username: &u.Username, Email: &u.Email, ID: u.ID})
			return err
		}
		if got := identifiers(owner); len(got) != 1 || got[0] != "carol@example.com" {
			t.Fatalf("owner identifiers = %v", got)
		}

		other.Username = "CAROL@example.com"
		if err := rename(other); !IsUserIdentityConflict(err) {
			t.Fatalf("username taken from another account's email: err = %v", err)
		}
		other.Username, other.Email = "Dan", "DAN@example.com"
		if err := rename(other); err != nil {
			t.Fatalf("case-only self rename: %v", err)
		}
		if got := identifiers(other); len(got) != 2 || got[0] != "dan" || got[1] != "dan@example.com" {
			t.Fatalf("identifiers after case-only rename = %v", got)
		}

		owner.Username = "carol"
		if err := rename(owner); err != nil {
			t.Fatal(err)
		}
		if got := identifiers(owner); len(got) != 2 || got[0] != "carol" || got[1] != "carol@example.com" {
			t.Fatalf("identifiers after rename = %v", got)
		}
		other.Username = "dan2"
		if err := rename(other); err != nil {
			t.Fatal(err)
		}
		freed := &models.User{Username: "newcomer", Email: "Dan@Example.com", Role: "user", IsActive: true}
		if err := s.Create(ctx, freed); !IsUserIdentityConflict(err) {
			t.Fatalf("email still held by dan2: err = %v", err)
		}
		freed.Email = "newcomer@example.com"
		freed.Username = "DAN"
		freed.ID = ""
		if err := s.Create(ctx, freed); err != nil {
			t.Fatalf("username released by a rename: %v", err)
		}

		if err := s.db.DB(ctx).Queries.DeleteUser(ctx, owner.ID); err != nil {
			t.Fatal(err)
		}
		if got := identifiers(owner); len(got) != 0 {
			t.Fatalf("identifiers after delete = %v", got)
		}
		reuse := &models.User{Username: "carol@example.com", Email: "carol-new@example.com", Role: "user", IsActive: true}
		if err := s.Create(ctx, reuse); err != nil {
			t.Fatalf("identifier released by delete: %v", err)
		}
	})
}

func TestIsUserIdentityConflict(t *testing.T) {
	for name, want := range map[string]bool{
		"users_username_key": true, "users_email_key": true,
		"users_username_lower_key": true, "users_email_lower_key": true,
		"user_identifiers_pkey": true, "users_oidc_sub_key": false, "users_discord_id_key": false,
	} {
		if got := IsUserIdentityConflict(fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: "23505", ConstraintName: name})); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	if IsUserIdentityConflict(&pgconn.PgError{Code: "23503", ConstraintName: "users_username_key"}) {
		t.Error("non-unique error code matched")
	}
	if IsUserIdentityConflict(errors.New("boom")) {
		t.Error("plain error matched")
	}
}

func TestUserIdentifiersStayConsistent(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	s := NewUsersStore(d)
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	owners := func(identifier string) []string {
		t.Helper()
		rows, err := d.Raw(ctx, `SELECT user_id FROM user_identifiers WHERE identifier = $1`, identifier)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	create := func(username, email string) *models.User {
		t.Helper()
		u := &models.User{Username: username, Email: email, Role: "user", IsActive: true}
		if err := s.Create(ctx, u); err != nil {
			t.Fatalf("create %s/%s: %v", username, email, err)
		}
		return u
	}

	t.Run("id change", func(t *testing.T) {
		u := create("idchange", "idchange@example.com")
		exec(`UPDATE users SET id = 'idchange-new' WHERE id = $1`, u.ID)
		for _, ident := range []string{"idchange", "idchange@example.com"} {
			if got := owners(ident); len(got) != 1 || got[0] != "idchange-new" {
				t.Errorf("%s owners = %v, want [idchange-new]", ident, got)
			}
		}
	})

	t.Run("orphan from a trigger-disabled delete is healed", func(t *testing.T) {
		u := create("ghost", "ghost@example.com")
		exec(`ALTER TABLE users DISABLE TRIGGER users_drop_identifiers`)
		exec(`DELETE FROM users WHERE id = $1`, u.ID)
		exec(`ALTER TABLE users ENABLE TRIGGER users_drop_identifiers`)
		if got := owners("ghost"); len(got) != 1 || got[0] != u.ID {
			t.Fatalf("orphan not left behind: %v", got)
		}
		exec(`INSERT INTO user_identifiers (identifier, user_id) VALUES ('phantom', 'no-such-user')`)
		heir := create("Ghost", "Phantom")
		for _, ident := range []string{"ghost", "phantom"} {
			if got := owners(ident); len(got) != 1 || got[0] != heir.ID {
				t.Errorf("%s owners = %v, want [%s]", ident, got, heir.ID)
			}
		}
		if got := owners("ghost@example.com"); len(got) != 1 {
			t.Errorf("unclaimed orphan should stay until claimed: %v", got)
		}
	})

	t.Run("shadowing objects are ignored", func(t *testing.T) {
		tx, err := d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		for _, sql := range []string{
			`CREATE TEMP TABLE user_identifiers (identifier TEXT, user_id TEXT)`,
			`CREATE FUNCTION pg_temp.lower(text) RETURNS text LANGUAGE sql AS $$ SELECT 'shadowed' $$`,
			`INSERT INTO users (id, username, email, role, updated_at) VALUES ('shadow', 'Shadow', 'shadow@example.com', 'user', NOW())`,
		} {
			if _, err := tx.Exec(ctx, sql); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
		var temp, real int
		if err := tx.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM pg_temp.user_identifiers), (SELECT COUNT(*) FROM public.user_identifiers WHERE user_id = 'shadow' AND identifier IN ('shadow', 'shadow@example.com'))`).Scan(&temp, &real); err != nil {
			t.Fatal(err)
		}
		if temp != 0 || real != 2 {
			t.Fatalf("temp rows = %d, real rows = %d; want 0 and 2", temp, real)
		}
	})

	t.Run("truncate", func(t *testing.T) {
		create("trunc", "trunc@example.com")
		exec(`TRUNCATE users CASCADE`)
		var n int
		if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM user_identifiers`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("identifiers after TRUNCATE users = %d, err = %v", n, err)
		}
		create("trunc", "trunc@example.com")
	})
}
