package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
)

func TestUnlinkPortalIsSuperadminOnlyAndLetsTheEmailBindAgain(t *testing.T) {
	f := newPortalFixture(t)
	h := &UsersHandler{users: f.users, permissions: store.NewPermissionsStore(f.d), audit: store.NewAuditLogsStore(f.d)}
	withRole := func(u *models.User, role string) *models.User {
		t.Helper()
		if _, err := f.d.Exec(f.ctx, `UPDATE users SET role = $1 WHERE id = $2`, role, u.ID); err != nil {
			t.Fatal(err)
		}
		return f.reload(u.ID)
	}
	super := withRole(f.create("super", "super@example.test", true, false, true), "superadmin")
	admin := withRole(f.create("admin", "admin@example.test", true, false, true), "admin")
	unlink := func(targetID string, caller *models.User, tokenRole string) *httptest.ResponseRecorder {
		t.Helper()
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("userId", targetID)
		ctx := context.WithValue(f.ctx, chi.RouteCtxKey, rctx)
		ctx = context.WithValue(ctx, middleware.UserIDKey, caller.ID)
		ctx = context.WithValue(ctx, middleware.UserRoleKey, tokenRole)
		ctx = context.WithValue(ctx, middleware.SessionIDKey, liveSession(t, ctx, f.d, caller.ID))
		rec := httptest.NewRecorder()
		h.UnlinkPortal(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx))
		return rec
	}
	auditRows := func(targetID string) string {
		t.Helper()
		var rows string
		if err := f.d.RawQueryRow(f.ctx, `SELECT coalesce(string_agg(success::text || ' ' || coalesce(details, ''), '; ' ORDER BY created_at), '') FROM audit_logs WHERE event = 'user_portal_unlink' AND target_user_id = $1`, targetID).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}

	oldSub := portalSub("100", "bound@example.test")
	newSub := portalSub("101", "bound@example.test")
	target := f.create("bound", "bound@example.test", false, false, true)
	f.bind(target, oldSub)
	if rec := f.handoff(f.claims(newSub, "bound@example.test", "")); rec.Code != http.StatusForbidden {
		t.Fatalf("re-created contact before unlink: %d %s", rec.Code, rec.Body.String())
	}

	if rec := unlink(target.ID, admin, "admin"); rec.Code != http.StatusForbidden {
		t.Fatalf("admin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := unlink(target.ID, admin, "superadmin"); rec.Code != http.StatusForbidden {
		t.Fatalf("token says superadmin, row says admin: %d %s", rec.Code, rec.Body.String())
	}
	if got := f.reload(target.ID).PortalSubject; got == nil || *got != oldSub {
		t.Fatal("binding changed by a refused unlink")
	}
	if rows := auditRows(target.ID); strings.Count(rows, `false {"reason":"insufficient_role"}`) != 2 {
		t.Fatalf("refusals not audited: %s", rows)
	}

	sess, err := storetest.Session(f.ctx, f.d, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec := unlink(target.ID, super, "superadmin"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Client portal sign-in unlinked") {
		t.Fatalf("superadmin: %d %s", rec.Code, rec.Body.String())
	}
	if f.reload(target.ID).PortalSubject != nil {
		t.Fatal("subject still stored")
	}
	if rows := auditRows(target.ID); !strings.Contains(rows, `true {"previous_sub":"`+oldSub+`","relink_allowed_until":"`) {
		t.Fatalf("success not audited: %s", rows)
	}
	if st, err := store.NewSessionsStore(f.d).GetAuthState(f.ctx, sess.ID, target.ID); err == nil && st != nil {
		t.Fatal("session survived the unlink")
	}

	if rec := unlink(target.ID, super, "superadmin"); rec.Code != http.StatusOK {
		t.Fatalf("unlinked again resets the relink window: %d %s", rec.Code, rec.Body.String())
	}
	if rec := unlink(admin.ID, super, "superadmin"); rec.Code != http.StatusBadRequest {
		t.Fatalf("never linked: %d %s", rec.Code, rec.Body.String())
	}
	if rec := unlink(super.ID, super, "superadmin"); rec.Code != http.StatusBadRequest {
		t.Fatalf("self: %d %s", rec.Code, rec.Body.String())
	}
	if rec := unlink(uuid.NewString(), super, "superadmin"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown user: %d %s", rec.Code, rec.Body.String())
	}

	if rec := f.handoff(f.claims(newSub, "bound@example.test", "")); !signedIn(rec) {
		t.Fatalf("re-bind by email after unlink: %d %s", rec.Code, rec.Body.String())
	}
	if got := f.reload(target.ID).PortalSubject; got == nil || *got != newSub {
		t.Fatalf("new subject not bound: %v", got)
	}
	if resp := userToAdminResponse(f.reload(target.ID)); resp["portal_linked"] != true {
		t.Fatalf("portal_linked: %v", resp["portal_linked"])
	}
}
