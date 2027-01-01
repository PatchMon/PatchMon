package handler

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestGroupGone(t *testing.T) {
	t.Parallel()
	group := &pgconn.PgError{Code: "23503", ConstraintName: "auto_enrollment_tokens_default_host_group_id_fkey"}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"group deleted": {fmt.Errorf("update: %w", group), true},
		"other parent":  {&pgconn.PgError{Code: "23503", ConstraintName: "auto_enrollment_tokens_created_by_user_id_fkey"}, false},
		"other error":   {errors.New("host_group"), false},
		"none":          {nil, false},
	} {
		if got := groupGone(tc.err); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
