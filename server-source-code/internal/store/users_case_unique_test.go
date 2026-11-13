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
}
