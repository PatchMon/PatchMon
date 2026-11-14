package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestCoordinationRulesAPI(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("db1")
	f.host("web1")
	f.group("web", "web1")
	perms := store.NewPermissionsStore(f.d)
	if err := perms.UpsertRole(f.ctx, &models.RolePermission{ID: "r-pol", Role: "pol_only", CanViewHosts: true, CanManagePolicies: true}); err != nil {
		t.Fatal(err)
	}
	h := NewCoordinationHandler(store.NewCoordinationStore(f.d), store.NewAuditLogsStore(f.d), perms)
	as := func(role string, fn http.HandlerFunc, method, body string, params ...string) (int, string) {
		t.Helper()
		saved := f.ctx
		f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, role)
		defer func() { f.ctx = saved }()
		rec := f.do(fn, method, "/", body, params...)
		return rec.Code, rec.Body.String()
	}
	after := `{"name":"Web after DB","kind":"after","wait_minutes":60,"targets":[{"type":"group","id":"web"},{"type":"host","id":"db1","role":"predecessor"}]}`
	if code, _ := as("pol_only", h.Create, http.MethodPost, after); code != http.StatusForbidden {
		t.Errorf("create without can_manage_patching: %d", code)
	}
	for _, bad := range []string{
		`{"name":"","kind":"after","targets":[{"type":"host","id":"db1"}]}`,
		`{"name":"x","kind":"max_concurrent","targets":[{"type":"host","id":"db1"}]}`,
		`{"name":"x","kind":"mutually_exclusive","limit_count":2,"targets":[{"type":"host","id":"db1"}]}`,
		`{"name":"x","kind":"after","targets":[{"type":"host","id":"db1"}]}`,
		`{"name":"x","kind":"mutually_exclusive","targets":[{"type":"host","id":"db1","role":"predecessor"}]}`,
		`{"name":"x","kind":"sometimes","targets":[{"type":"host","id":"db1"}]}`,
		`{"name":"x","kind":"mutually_exclusive","wait_minutes":0,"targets":[{"type":"host","id":"db1"}]}`,
	} {
		if code, body := as("superadmin", h.Create, http.MethodPost, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, _ := as("superadmin", h.Create, http.MethodPost, `{"name":"x","kind":"mutually_exclusive","targets":[{"type":"host","id":"nope"}]}`); code != http.StatusNotFound {
		t.Errorf("unknown target: %d", code)
	}
	code, body := as("superadmin", h.Create, http.MethodPost, after)
	var rule struct {
		ID      string                     `json:"id"`
		Targets []store.CoordinationTarget `json:"targets"`
	}
	if code != http.StatusCreated || json.Unmarshal([]byte(body), &rule) != nil || len(rule.Targets) != 2 {
		t.Fatalf("create: %d %s", code, body)
	}
	if code, body := as("pol_only", h.Get, http.MethodGet, "", "ruleId", rule.ID); code != http.StatusOK || !strings.Contains(body, "Web after DB") {
		t.Errorf("get: %d %s", code, body)
	}
	if code, body := as("superadmin", h.Update, http.MethodPut, `{"name":"Two at a time","kind":"max_concurrent","limit_count":2,"reboots_only":true,"targets":[{"type":"group","id":"web"}]}`, "ruleId", rule.ID); code != http.StatusOK || !strings.Contains(body, `"reboots_only":true`) {
		t.Errorf("update: %d %s", code, body)
	}
	if code, body := as("pol_only", h.List, http.MethodGet, ""); code != http.StatusOK || !strings.Contains(body, "Two at a time") {
		t.Errorf("list: %d %s", code, body)
	}
	if code, _ := as("pol_only", h.Delete, http.MethodDelete, "", "ruleId", rule.ID); code != http.StatusForbidden {
		t.Errorf("delete without can_manage_patching: %d", code)
	}
	if code, _ := as("superadmin", h.Delete, http.MethodDelete, "", "ruleId", rule.ID); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code, _ := as("superadmin", h.Get, http.MethodGet, "", "ruleId", rule.ID); code != http.StatusNotFound {
		t.Errorf("deleted rule: %d", code)
	}
	for _, ev := range []string{"coordination_rule_created", "coordination_rule_updated", "coordination_rule_deleted"} {
		if n := f.auditCount(ev); n != 1 {
			t.Errorf("%s audit rows %d", ev, n)
		}
	}
}
