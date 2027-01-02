package handler

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestPatchAllLeftOutIsShownForWindowsHosts(t *testing.T) {
	f := newPostPatchFixture(t)
	admin := clarityCaller{t: t, d: f.d, role: "superadmin"}
	add := func(d *database.DB, host, columns, values string) {
		t.Helper()
		id := uuid.NewString()
		clarityExec(t, d, `INSERT INTO packages (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW())`, id)
		clarityExec(t, d, `INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, last_checked, `+columns+`)
			VALUES ($1, $2, $1, 'pending', true, NOW(), `+values+`)`, id, host)
	}
	for os, windows := range map[string]bool{"Windows 11": true, "Ubuntu": false} {
		host := newAgentHost(t, f.d)
		clarityExec(t, f.d, `UPDATE hosts SET os_type = $2 WHERE id = $1`, host, os)
		add(f.d, host, "wua_guid, wua_update_type", "'7f1b0c5e-1111-2222-3333-444455556666', 'Driver'")
		add(f.d, host, "wua_guid, wua_update_type", "'7f1b0c5e-1111-2222-3333-444455556667', 'Software'")
		run := f.runningRun(host, "never")

		if _, shown := admin.getRun(f.h, run)["patch_all_left_out"]; shown {
			t.Errorf("%s: a running run says what is left", os)
		}
		clarityExec(t, f.d, `UPDATE patch_runs SET status = 'completed' WHERE id = $1`, run)
		left, _ := admin.getRun(f.h, run)["patch_all_left_out"].(map[string]any)
		if (left["driver"] == float64(1) && len(left) == 1) != windows {
			t.Errorf("%s: the finished run says %v is left", os, left)
		}

		if windows {
			for status, dryRun := range map[string]bool{"cancelled": false, "declined": false, "approved": false, "validated": true, "failed": true} {
				clarityExec(t, f.d, `UPDATE patch_runs SET status = $2, dry_run = $3 WHERE id = $1`, run, status, dryRun)
				if got, shown := admin.getRun(f.h, run)["patch_all_left_out"]; shown {
					t.Errorf("a %s run (dry run %v) says %v is left", status, dryRun, got)
				}
			}
		}

		_, preview := admin.call(f.h.PreviewRun, http.MethodGet, "/patching/preview-run?host_id="+host, nil, "")
		plan, _ := preview["patch_all"].(map[string]any)
		if (plan["updates"] == float64(1)) != windows {
			t.Errorf("%s: the preview says %v", os, preview["patch_all"])
		}
	}
}
