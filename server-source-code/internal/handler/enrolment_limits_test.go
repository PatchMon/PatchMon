package handler

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *enrolFixture) hostsOf(tokenID string) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM hosts WHERE enrolment_token_id = $1`, tokenID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *enrolFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func TestParallelEnrolmentsStayWithinTheDailyLimit(t *testing.T) {
	f := newEnrolFixture(t)
	tokID, key, secret := f.token(3, 0)
	var created, refused atomic.Int32
	parallel(20, func() {
		name := "race-" + uuid.NewString()[:8]
		switch code, out := f.enrol(key, secret, map[string]any{"friendly_name": name, "machine_id": name}); {
		case code == http.StatusCreated:
			created.Add(1)
		case code == http.StatusTooManyRequests && out["error"] == "Rate limit exceeded" && out["message"] == "Maximum hosts per day allowed for this token":
			refused.Add(1)
		default:
			t.Errorf("%d %v", code, out)
		}
	})
	if created.Load() != 3 || refused.Load() != 17 || f.hostsOf(tokID) != 3 || f.createdToday(tokID) != 3 {
		t.Errorf("created %d, refused %d, rows %d, counted %d", created.Load(), refused.Load(), f.hostsOf(tokID), f.createdToday(tokID))
	}
}

func TestTheDailyLimitFollowsTheDatabaseDay(t *testing.T) {
	f := newEnrolFixture(t)
	for _, tc := range []struct {
		name          string
		max, today    int
		resetDate     string
		want, counted int
	}{
		{"a full token on the same day", 2, 2, "CURRENT_DATE", http.StatusTooManyRequests, 2},
		{"a full token the next day", 2, 2, "CURRENT_DATE - 1", http.StatusCreated, 1},
		{"room left", 2, 1, "CURRENT_DATE", http.StatusCreated, 2},
		{"no limit", 0, 500, "CURRENT_DATE", http.StatusCreated, 501},
	} {
		tokID, key, secret := f.token(tc.max, tc.today)
		f.exec(`UPDATE auto_enrollment_tokens SET last_reset_date = `+tc.resetDate+` WHERE id = $1`, tokID)
		if code, out := f.enrol(key, secret, map[string]any{"friendly_name": "day-" + uuid.NewString()[:8]}); code != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.name, code, out, tc.want)
		}
		if n := f.createdToday(tokID); n != tc.counted {
			t.Errorf("%s: counted %d, want %d", tc.name, n, tc.counted)
		}
	}
}

func TestAFailedEnrolmentIsNotCounted(t *testing.T) {
	f := newEnrolFixture(t)
	tokID, key, secret := f.token(1, 0)
	missing := uuid.NewString()
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, missing)
	f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = $2 WHERE id = $1`, tokID, missing)
	f.exec(`CREATE FUNCTION refuse_membership() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.host_group_id = '` + missing + `' THEN RAISE EXCEPTION 'no'; END IF; RETURN NEW; END $$`)
	f.exec(`CREATE TRIGGER refuse_membership BEFORE INSERT ON host_group_memberships FOR EACH ROW EXECUTE FUNCTION refuse_membership()`)
	t.Cleanup(func() { f.exec(`DROP FUNCTION refuse_membership() CASCADE`) })
	if code, out := f.enrol(key, secret, map[string]any{"friendly_name": "fails"}); code != http.StatusInternalServerError {
		t.Fatalf("%d %v", code, out)
	}
	if f.createdToday(tokID) != 0 || f.hostsOf(tokID) != 0 {
		t.Errorf("counted %d, rows %d", f.createdToday(tokID), f.hostsOf(tokID))
	}
	f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = NULL WHERE id = $1`, tokID)
	if code, out := f.enrol(key, secret, map[string]any{"friendly_name": "works"}); code != http.StatusCreated {
		t.Errorf("after a failure: %d %v", code, out)
	}
}

func TestParallelHostCreationStaysWithinTheHostLimit(t *testing.T) {
	const limit = 4
	d := pgtest.OpenEmpty(t)
	kr, err := licfmt.NewKeyring()
	if err != nil {
		t.Fatal(err)
	}
	hosts := store.NewHostsStore(d).WithSeatPolicy(license.NewService(store.NewLicenseStore(d), kr, nil, license.Config{}, nil))
	groups, settings := store.NewHostGroupsStore(d), store.NewSettingsStore(d)
	f := &enrolFixture{t: t, d: d, hosts: hosts, h: NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(d), groups, hosts, settings, &fakePresence{seen: map[string]bool{}}, slog.Default(), &config.Config{})}
	create := NewHostsHandler(hosts, groups, settings, nil, nil, nil, nil, d, nil)
	tokID, key, secret := f.token(100, 0)
	maxHosts := limit
	ctx := hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{MaxHosts: &maxHosts})

	var created, refused, n atomic.Int32
	parallel(24, func() {
		body := `{"friendly_name":"seat-` + uuid.NewString()[:8] + `"}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx)
		rec := httptest.NewRecorder()
		if n.Add(1)%2 == 0 {
			create.Create(rec, req)
		} else {
			req.Header.Set("X-Auto-Enrollment-Key", key)
			req.Header.Set("X-Auto-Enrollment-Secret", secret)
			f.h.Enroll(rec, req)
		}
		switch {
		case rec.Code == http.StatusCreated:
			created.Add(1)
		case rec.Code == http.StatusPaymentRequired && strings.Contains(rec.Body.String(), "host_limit_reached"):
			refused.Add(1)
		default:
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
	var rows int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM hosts`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if created.Load() != limit || refused.Load() != 24-limit || rows != limit {
		t.Errorf("created %d, refused %d, rows %d", created.Load(), refused.Load(), rows)
	}
	if f.createdToday(tokID) != f.hostsOf(tokID) {
		t.Errorf("counted %d for %d hosts", f.createdToday(tokID), f.hostsOf(tokID))
	}
}

type enrolHostsAfter struct {
	*store.HostsStore
	before func()
}

func (s enrolHostsAfter) CreateWithGroups(ctx context.Context, h *models.Host, groupIDs []string, check store.PolicyWriteCheck) error {
	s.before()
	return s.HostsStore.CreateWithGroups(ctx, h, groupIDs, check)
}

func TestATokenThatStopsWorkingDuringAnEnrolmentCreatesNoHost(t *testing.T) {
	f := newEnrolFixture(t)
	for name, change := range map[string]string{
		"switched off": `UPDATE auto_enrollment_tokens SET is_active = false WHERE id = $1`,
		"expired":      `UPDATE auto_enrollment_tokens SET expires_at = NOW() - INTERVAL '1 second' WHERE id = $1`,
		"deleted":      `DELETE FROM auto_enrollment_tokens WHERE id = $1`,
	} {
		tokID, key, secret := f.token(5, 0)
		f.h.hosts = enrolHostsAfter{f.hosts, func() { f.exec(change, tokID) }}
		host := "late-" + uuid.NewString()[:8]
		code, out := f.enrol(key, secret, map[string]any{"friendly_name": host})
		if code != http.StatusUnauthorized || out["error"] != "Invalid or inactive token" {
			t.Errorf("%s: %d %v", name, code, out)
		}
		var n int
		if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM hosts WHERE friendly_name = $1`, host).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d hosts %v", name, n, err)
		}
	}
	tokID, key, secret := f.token(5, 0)
	f.exec(`UPDATE auto_enrollment_tokens SET expires_at = NOW() + INTERVAL '1 hour' WHERE id = $1`, tokID)
	f.h.hosts = f.hosts
	if code, out := f.enrol(key, secret, map[string]any{"friendly_name": "in-time"}); code != http.StatusCreated {
		t.Errorf("a token that expires later: %d %v", code, out)
	}
}
