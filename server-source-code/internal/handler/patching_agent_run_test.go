package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func agentRunStatus(t *testing.T, d *database.DB, runID string) int {
	t.Helper()
	h := &PatchingHandler{patchRuns: store.NewPatchRunsStore(d), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", runID)
	req := httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/output", nil)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	if _, ok := h.agentRunFromRequest(rec, req, &models.Host{ID: uuid.NewString()}); ok {
		t.Fatal("unexpected run")
	}
	return rec.Code
}

func TestAgentRunLookupSeparatesMissingFromFailure(t *testing.T) {
	if code := agentRunStatus(t, pgtest.Open(t), uuid.NewString()); code != http.StatusNotFound {
		t.Fatalf("missing run: %d, want 404", code)
	}
	broken, err := database.NewFromURL(context.Background(), pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	broken.Close()
	if code := agentRunStatus(t, broken, uuid.NewString()); code != http.StatusInternalServerError {
		t.Fatalf("store failure: %d, want 500", code)
	}
}
