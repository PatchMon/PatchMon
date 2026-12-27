package store

import (
	"testing"
	"time"
)

// A node starts no task later than 10 minutes after it began the job. Asked earlier, it could answer that there is no snapshot, and make it after that.
func TestASnapshotIsWaitedForLongerThanItsNodeMayTake(t *testing.T) {
	for _, op := range []string{GuestJobSnapshotCreate, GuestJobSnapshotDelete} {
		if wait := guestJobTimeouts[op] + guestJobSlack; wait < 11*time.Minute {
			t.Errorf("%s is given up after %s, want 11 minutes or more", op, wait)
		}
	}
}
