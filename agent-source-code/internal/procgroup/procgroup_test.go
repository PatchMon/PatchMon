package procgroup

import (
	"context"
	"testing"
	"time"
)

func TestStopCancelsTrackedAndRefusesNew(t *testing.T) {
	tr := NewTracker()
	ctx, release := tr.Track(context.Background())
	defer release()
	tr.Stop(0)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("Stop did not cancel a tracked context")
	}
	if !tr.Stopping() {
		t.Fatal("Stopping is false after Stop")
	}
	late, lateRelease := tr.Track(context.Background())
	defer lateRelease()
	if late.Err() == nil {
		t.Fatal("a context tracked after Stop is live")
	}
	waitEmpty(t, tr)
}

func waitEmpty(t *testing.T, tr *Tracker) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for tr.Len() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d entries left, want 0", tr.Len())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestReleaseFreesTheEntry(t *testing.T) {
	tr := NewTracker()
	_, release := tr.Track(context.Background())
	if tr.Len() != 1 {
		t.Fatalf("%d entries, want 1", tr.Len())
	}
	release()
	release()
	if tr.Len() != 0 {
		t.Fatalf("%d entries after release, want 0", tr.Len())
	}
}

func TestContextEndReleasesTheEntry(t *testing.T) {
	tr := NewTracker()
	parent, cancel := context.WithCancel(context.Background())
	tr.Track(parent)
	cancel()
	waitEmpty(t, tr)
}
