package commands

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"patchmon-agent/internal/config"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

func withDockerAccessHarness(t *testing.T) *[]models.IntegrationSetupStatus {
	t.Helper()
	prevCfg, prevLogger, prevSend := cfgManager, logger, sendDockerAccess
	cfgManager = config.New()
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	dockerAccessState = dockerAccessReport{}
	var mu sync.Mutex
	var sent []models.IntegrationSetupStatus
	sendDockerAccess = func(_ context.Context, s *models.IntegrationSetupStatus) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, *s)
		return nil
	}
	prevNow := dockerAccessNow
	t.Cleanup(func() {
		cfgManager, logger, sendDockerAccess, dockerAccessNow = prevCfg, prevLogger, prevSend, prevNow
		dockerAccessState = dockerAccessReport{}
	})
	return &sent
}

func TestDockerAccessIsReportedOncePerChange(t *testing.T) {
	sent := withDockerAccessHarness(t)
	ctx := context.Background()

	noteDockerAccess(dockerAccessBlocked, "host policy sets allow_docker_socket: false\nin policy.yaml")
	flushDockerAccess(ctx)
	noteDockerAccess(dockerAccessBlocked, "host policy sets allow_docker_socket: false\nin policy.yaml")
	flushDockerAccess(ctx)
	if len(*sent) != 1 {
		t.Fatalf("an unchanged status was sent %d times", len(*sent))
	}
	got := (*sent)[0]
	if got.Integration != "docker" || got.Status != dockerAccessBlocked {
		t.Errorf("sent %+v", got)
	}
	for _, r := range got.Message {
		if r == '\n' || r == '\r' {
			t.Fatalf("message was not sanitised: %q", got.Message)
		}
	}

	noteDockerAccess(dockerAccessReady, "")
	flushDockerAccess(ctx)
	if len(*sent) != 2 || (*sent)[1].Status != dockerAccessReady {
		t.Fatalf("the fix was not reported: %+v", *sent)
	}

	noteDockerAccess("", "")
	flushDockerAccess(ctx)
	if len(*sent) != 2 {
		t.Fatalf("an empty result must report nothing: %+v", *sent)
	}

	noteDockerAccess(dockerAccessNone, "")
	flushDockerAccess(ctx)
	if len(*sent) != 2 {
		t.Fatalf("\"none\" after ready must not delete the stored ready status: %+v", *sent)
	}

	noteDockerAccess(dockerAccessBlocked, "refused")
	flushDockerAccess(ctx)
	noteDockerAccess(dockerAccessNone, "")
	flushDockerAccess(ctx)
	if len(*sent) != 4 || (*sent)[3].Status != dockerAccessNone {
		t.Fatalf("turning the integration off must clear a blocked status: %+v", *sent)
	}
}

func TestDockerAccessRetriesAFailedSend(t *testing.T) {
	sent := withDockerAccessHarness(t)
	fail := true
	inner := sendDockerAccess
	sendDockerAccess = func(ctx context.Context, s *models.IntegrationSetupStatus) error {
		if fail {
			return errors.New("server unreachable")
		}
		return inner(ctx, s)
	}
	noteDockerAccess(dockerAccessUnavailable, "socket refused")
	flushDockerAccess(context.Background())
	if len(*sent) != 0 {
		t.Fatalf("sent while failing: %+v", *sent)
	}
	fail = false
	flushDockerAccess(context.Background())
	if len(*sent) != 1 || (*sent)[0].Status != dockerAccessUnavailable {
		t.Fatalf("not retried: %+v", *sent)
	}
}

func TestWatchDockerAccessRechecksOnlyWhenTheFingerprintChanges(t *testing.T) {
	withDockerAccessHarness(t)
	var fp atomic.Value
	fp.Store("policy=1")
	var checks atomic.Int32
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		watchDockerAccess(5*time.Millisecond, func() string { return fp.Load().(string) }, func() { checks.Add(1) }, done)
		close(finished)
	}()
	time.Sleep(40 * time.Millisecond)
	if n := checks.Load(); n != 0 {
		t.Fatalf("checked %d times with no change", n)
	}
	fp.Store("policy=2")
	deadline := time.Now().Add(2 * time.Second)
	for checks.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := checks.Load(); n != 1 {
		t.Fatalf("checks after one policy.yaml change = %d, want 1", n)
	}
	time.Sleep(30 * time.Millisecond)
	if n := checks.Load(); n != 1 {
		t.Fatalf("re-checked without another change: %d", n)
	}
	close(done)
	<-finished
}

func TestNoneIsNeverSentFirst(t *testing.T) {
	sent := withDockerAccessHarness(t)
	noteDockerAccess(dockerAccessNone, "")
	flushDockerAccess(context.Background())
	if len(*sent) != 0 {
		t.Fatalf("an agent that never reported must not clear the status: %+v", *sent)
	}
}

func TestDockerAccessIsResentBeforeTheServerCopyExpires(t *testing.T) {
	sent := withDockerAccessHarness(t)
	now := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	dockerAccessNow = func() time.Time { return now }
	noteDockerAccess(dockerAccessBlocked, "refused")
	flushDockerAccess(context.Background())
	now = now.Add(23 * time.Hour)
	flushDockerAccess(context.Background())
	if len(*sent) != 1 {
		t.Fatalf("re-sent too early: %d", len(*sent))
	}
	now = now.Add(time.Hour)
	flushDockerAccess(context.Background())
	if len(*sent) != 2 || (*sent)[1].Status != dockerAccessBlocked {
		t.Fatalf("not re-sent after 24h: %+v", *sent)
	}
}

func TestForcedReportResendsTheCurrentStatus(t *testing.T) {
	sent := withDockerAccessHarness(t)
	noteDockerAccess(dockerAccessBlocked, "refused")
	flushDockerAccess(context.Background())
	forceDockerAccessReport()
	flushDockerAccess(context.Background())
	if len(*sent) != 2 || (*sent)[1].Status != dockerAccessBlocked {
		t.Fatalf("refresh did not re-send the access state: %+v", *sent)
	}
}
