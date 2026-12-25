package queue

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/hibiken/asynq"
)

const loggedAPIID = "patchmon_0123456789abcdef"

func TestTaskLogsCarryNoAPIID(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	boom := asynq.HandlerFunc(func(context.Context, *asynq.Task) error { return errors.New("boom") })

	reg := agentregistry.New()
	report := NewReportNowHandler(reg, nil, nil, log)
	tasks := map[string]asynq.Handler{}
	for name, h := range map[string]asynq.Handler{
		"failing":                    boom,
		TypeReportNow:                report,
		TypeRefreshIntegrationStatus: NewRefreshIntegrationStatusHandler(reg, nil, nil, log),
		TypeDockerInventoryRefresh:   NewDockerInventoryRefreshHandler(reg, nil, nil, log),
	} {
		tasks[name] = loggingHandler(name, h, log)
	}
	task, err := NewReportNowTask(loggedAPIID, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, h := range tasks {
		buf.Reset()
		_ = h.ProcessTask(context.Background(), task)
		if got := buf.String(); strings.Contains(got, loggedAPIID) || !strings.Contains(got, logref.Agent(loggedAPIID)) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestRefreshTaskIDCarriesNoAPIID(t *testing.T) {
	if id := refreshIntegrationStatusTaskID(loggedAPIID); strings.Contains(id, loggedAPIID) || id != refreshIntegrationStatusTaskID(loggedAPIID) {
		t.Errorf("task ID = %q", id)
	}
}
