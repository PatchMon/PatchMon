package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestAnOverrideScheduleIsCheckedWithItsPolicy(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	p := &hostctx.DBResolver{Default: d}
	ph := NewPoliciesHandler(store.NewPoliciesStore(p), policy.NewResolver(store.NewPoliciesStore(p)), store.NewAuditLogsStore(p)).WithPermissions(store.NewPermissionsStore(p))
	host := insertBulkTestHost(t, d, "apt")
	put := func(settings string) (int, string) {
		rec := httptest.NewRecorder()
		ph.PutOverride(rec, httptest.NewRequest(http.MethodPut, "/hosts/"+host+"/policy-override", strings.NewReader(`{"settings":`+settings+`}`)).
			WithContext(fourEyesCtx(d, alice, map[string]string{"hostId": host})))
		return rec.Code, rec.Body.String()
	}
	if code, body := put(`{"version":1,"schedule":{"recurrence":"monthly_nth_weekday"}}`); code != http.StatusBadRequest || !strings.Contains(body, "settings.schedule.nth") {
		t.Fatalf("nothing supplies nth and weekday: %d %s", code, body)
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO policies (id, name, settings) VALUES ('nth', 'nth', '{"version":1,"schedule":{"nth":2,"weekday":3}}');
		INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('nth', 'host', '`+host+`')`); err != nil {
		t.Fatal(err)
	}
	if code, body := put(`{"version":1,"schedule":{"recurrence":"monthly_nth_weekday"}}`); code != http.StatusOK {
		t.Fatalf("the assigned policy supplies nth and weekday: %d %s", code, body)
	}
	if code, body := put(`{"version":1,"schedule":{"offset_days":4}}`); code != http.StatusBadRequest || !strings.Contains(body, "settings.schedule.offset_days") {
		t.Fatalf("offset_days without patch_tuesday after combining: %d %s", code, body)
	}
}
