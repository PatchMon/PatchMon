package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
)

// The pages ask once per policy that takes snapshots, before and after an assignment, a policy or the order changes.
func TestReadinessRequestsOfThePages(t *testing.T) {
	f := newPoliciesFixture(t)
	f.h.WithReadiness(NewGuestReadiness(f.d, agentregistry.New()))
	f.host("h1")
	f.group("servers", "h1")
	policyID := func(name, settings string) string {
		rec := f.do(f.h.Create, http.MethodPost, "/policies", `{"name":"`+name+`","settings":`+settings+`}`)
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.ID == "" {
			t.Fatalf("create %s: %d %s", name, rec.Code, rec.Body)
		}
		return p.ID
	}
	first := policyID("No snapshot", `{"version":1,"actions":[]}`)
	second := policyID("Snapshot", snapshotSettings)
	for _, id := range []string{first, second} {
		f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'group', 'servers')`, id)
	}
	ask := func(body string, status int) map[string]any {
		t.Helper()
		rec := f.do(f.h.Readiness, http.MethodPost, "/policies/readiness", body)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
		return got
	}
	request := `{"policy_id":"` + second + `"}`
	if got := ask(request, http.StatusOK); got["total"] != 0.0 {
		t.Errorf("before the change: %v", got)
	}
	if rec := f.do(f.h.Delete, http.MethodDelete, "/policies/"+first, "", "policyId", first); rec.Code >= 300 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := ask(request, http.StatusOK); got["total"] != 1.0 || got["hosts"].([]any)[0].(map[string]any)["host_id"] != "h1" {
		t.Errorf("after the change: %v", got)
	}
	ask(`{"policy_id":"`+first+`"}`, http.StatusNotFound)

	refused := ask(`{}`, http.StatusBadRequest)
	want, _ := json.Marshal(refused)
	var fixture any
	if err := json.Unmarshal(hvFixture(t, "readiness_refused.json"), &fixture); err != nil {
		t.Fatal(err)
	}
	if have, _ := json.Marshal(fixture); string(have) != string(want) {
		t.Errorf("a request without a policy or hosts answers %s, the fixture says %s", want, have)
	}
}
