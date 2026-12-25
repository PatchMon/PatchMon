package fleet

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// Provided licences attach here. Every field may be nil.
type licenceHooks struct {
	// confirmed may be missed if the process stops: msp_fleet_members.confirmed_at is the record.
	confirmed func(ctx context.Context, m db.MspFleetMember)
	// ended runs after the commit and may be missed in the same way: ended_at and ended_reason are the record.
	ended    func(ctx context.Context, m db.MspFleetMember, reason string)
	claim    func(ctx context.Context, m db.MspFleetMember) string
	received func(ctx context.Context, m *member, row db.MspFleetHome, claim string)
}

var hooks licenceHooks

func runConfirmed(ctx context.Context, m db.MspFleetMember) {
	if hooks.confirmed != nil {
		hooks.confirmed(context.WithoutCancel(ctx), m)
	}
}

func runEnded(ctx context.Context, m db.MspFleetMember) {
	if hooks.ended != nil {
		hooks.ended(context.WithoutCancel(ctx), m, deref(m.EndedReason))
	}
}

func claimFor(ctx context.Context, m db.MspFleetMember) string {
	if hooks.claim == nil {
		return ""
	}
	if c := hooks.claim(ctx, m); validRandomText(c, secretBytes) {
		return c
	}
	return ""
}

func receiveClaim(ctx context.Context, m *member, row db.MspFleetHome, claim string) {
	if hooks.received != nil && validRandomText(claim, secretBytes) {
		hooks.received(ctx, m, row, claim)
	}
}
