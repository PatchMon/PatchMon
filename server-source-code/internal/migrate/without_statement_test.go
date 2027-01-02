package migrate_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4/database"

	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

type stateErr struct{ msg, code string }

func (e stateErr) Error() string    { return fmt.Sprintf("pq: %s (%s)", e.msg, e.code) }
func (e stateErr) SQLState() string { return e.code }

func TestWithoutStatement(t *testing.T) {
	query := []byte("SELECT secret_body")
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"database message in Err", database.Error{Err: "migration failed: boom", OrigErr: stateErr{"boom", "P0001"}, Query: query}, "migration failed: boom (P0001)"},
		{"line number", database.Error{Err: "migration failed: syntax error (column 2)", OrigErr: stateErr{"syntax error", "42601"}, Query: query, Line: 2}, "migration failed: syntax error (column 2) (line 2) (42601)"},
		{"lost connection", database.Error{Err: "migration failed", OrigErr: errors.New("driver: bad connection"), Query: query}, "migration failed: driver: bad connection"},
		{"failed lock", &database.Error{Err: "try lock failed", OrigErr: stateErr{"canceling statement due to lock timeout", "55P03"}, Query: query}, "try lock failed: pq: canceling statement due to lock timeout (55P03)"},
		{"no Err", &database.Error{OrigErr: errors.New("unexpected EOF"), Query: query}, "unexpected EOF"},
		{"wrapped", fmt.Errorf("outer: %w", database.Error{Err: "migration failed", OrigErr: errors.New("EOF"), Query: query}), "migration failed: EOF"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := migrate.WithoutStatement(tc.err)
			if !ok {
				t.Fatal("reported no statement")
			}
			if got.Error() != tc.want {
				t.Errorf("message = %q, want %q", got.Error(), tc.want)
			}
			if strings.Contains(got.Error(), "secret_body") {
				t.Error("message holds the statement")
			}
			var v database.Error
			var p *database.Error
			if !errors.As(got, &v) && !errors.As(got, &p) {
				t.Error("original is no longer reachable")
			}
		})
	}
}

func TestWithoutStatementLeavesOtherErrorsAlone(t *testing.T) {
	plain := errors.New("plain")
	for name, err := range map[string]error{
		"plain":                 plain,
		"value without a query": database.Error{Err: "migration failed", OrigErr: plain},
		"pointer without query": &database.Error{OrigErr: plain},
	} {
		got, ok := migrate.WithoutStatement(err)
		if ok {
			t.Errorf("%s: reported a statement", name)
		}
		if got == nil || got.Error() != err.Error() {
			t.Errorf("%s: error changed to %v", name, got)
		}
	}
}
