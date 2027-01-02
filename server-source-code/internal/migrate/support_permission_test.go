package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestSupportPermissionIsOnForEveryExistingRole(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 120)
	if _, err := conn.Exec(ctx, `INSERT INTO role_permissions (id, role, can_view_dashboard, can_view_hosts, can_view_packages, can_view_reports, updated_at)
		VALUES ('sup_none', 'sup_none', false, false, false, false, NOW())`); err != nil {
		t.Fatal(err)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 121)
	rows, err := conn.Query(ctx, `SELECT role, can_use_support FROM role_permissions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var role string
		var support bool
		if err := rows.Scan(&role, &support); err != nil {
			t.Fatal(err)
		}
		if !support {
			t.Errorf("%s has no can_use_support", role)
		}
		seen[role] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"sup_none", "superadmin", "admin", "host_manager", "readonly", "user"} {
		if !seen[role] {
			t.Errorf("role %s was not checked", role)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, 120)
	var cols int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'role_permissions'
		AND column_name = 'can_use_support'`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != 0 {
		t.Fatal("down left can_use_support behind")
	}
}
