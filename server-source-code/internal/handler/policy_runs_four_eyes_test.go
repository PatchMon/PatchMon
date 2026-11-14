package handler

import (
	"context"
	"log/slog"
	"strconv"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
)

func TestSchedulerRunsARequesterLedToFollowFourEyes(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, true, alice)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	h := NewSchedulerPatchingHandler(&hostctx.DBResolver{Default: d}, &config.Config{}, client, inspector, nil, slog.Default())
	ctx := hostctx.WithDB(context.Background(), d)

	resumed, err := h.CreatePolicyRun(ctx, policysched.Run{HostID: insertBulkTestHost(t, d, "apt"), PolicyID: "policy-default", PolicyName: "Default",
		Trigger: "manual", RebootPolicy: "never", RequestedBy: &alice})
	if err != nil {
		t.Fatal(err)
	}
	status, pinned, snapID, _ := runStatus(t, d, resumed)
	if status != "pending_approval" || pinned == nil || !*pinned || snapID == nil || *snapID != alice {
		pin, req := "null", "null"
		if pinned != nil {
			pin = strconv.FormatBool(*pinned)
		}
		if snapID != nil {
			req = *snapID
		}
		t.Fatalf("run a rollout resume led to: status %s, pinned %s, requester %s; want pending_approval, pinned true, %s", status, pin, req, alice)
	}

	scheduled, err := h.CreatePolicyRun(ctx, policysched.Run{HostID: insertBulkTestHost(t, d, "apt"), PolicyID: "policy-default", PolicyName: "Default",
		Trigger: "manual", RebootPolicy: "never"})
	if err != nil {
		t.Fatal(err)
	}
	if status, _, _, _ := runStatus(t, d, scheduled); status == "pending_approval" {
		t.Fatalf("a run nobody requested waits for approval: %s", status)
	}
}
