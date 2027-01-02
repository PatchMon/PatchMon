package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestVersionCheckReturnsTheTimeItRecorded(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(ctx, `UPDATE settings SET last_update_check = '2020-01-01 00:00:00'`); err != nil {
		t.Fatal(err)
	}
	settings := store.NewSettingsStore(d)
	h := &SettingsHandler{settings: settings, lookupTXT: func(string) (string, error) { return "9.9.9", nil }}
	rec := httptest.NewRecorder()
	h.VersionCheckUpdates("1.0.0")(rec, httptest.NewRequest(http.MethodGet, "/api/v1/version/check-updates", nil).WithContext(ctx))
	var resp struct {
		LastUpdateCheck string `json:"lastUpdateCheck"`
		LatestVersion   string `json:"latestVersion"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	got, err := time.Parse(time.RFC3339, resp.LastUpdateCheck)
	if err != nil {
		t.Fatalf("lastUpdateCheck %q: %v", resp.LastUpdateCheck, err)
	}
	s, err := settings.GetFirst(ctx)
	if err != nil || s.LastUpdateCheck == nil {
		t.Fatal(err)
	}
	if got.Unix() != s.LastUpdateCheck.Unix() || time.Since(got) > time.Minute {
		t.Fatalf("returned %s, recorded %s", resp.LastUpdateCheck, s.LastUpdateCheck.Format(time.RFC3339))
	}
}

func TestAFailedVersionCheckIsNotRecorded(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(ctx, `UPDATE settings SET last_update_check = '2020-01-01 00:00:00', latest_version = NULL`); err != nil {
		t.Fatal(err)
	}
	settings := store.NewSettingsStore(d)
	for name, lookup := range map[string]func(string) (string, error){
		"no answer":    func(string) (string, error) { return "", errors.New("no such host") },
		"not a number": func(string) (string, error) { return "hello", nil },
		"free text":    func(string) (string, error) { return "9.9.9 call 0800 to update", nil },
	} {
		h := &SettingsHandler{settings: settings, lookupTXT: lookup}
		rec := httptest.NewRecorder()
		h.VersionCheckUpdates("1.0.0")(rec, httptest.NewRequest(http.MethodGet, "/api/v1/version/check-updates", nil).WithContext(ctx))
		s, err := settings.GetFirst(ctx)
		if rec.Code != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %v", name, rec.Code, err)
		}
		if s.LatestVersion != nil || s.LastUpdateCheck == nil || s.LastUpdateCheck.Year() != 2020 {
			t.Errorf("%s: recorded %v at %v", name, s.LatestVersion, s.LastUpdateCheck)
		}
	}
}
