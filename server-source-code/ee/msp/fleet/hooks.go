package fleet

import (
	"context"
	"sync/atomic"
)

// Member identifies one membership to the licence hooks.
type Member struct {
	MembershipID string
	InstallID    string
	ClientID     string
}

// LicenceHooks is where provided licences attach. Every field may be nil.
type LicenceHooks struct {
	// Confirmed runs on the home after the confirmation is stored. It may be missed if the process stops: msp_fleet_members.confirmed_at is the record.
	Confirmed func(ctx context.Context, m Member)
	// Claim runs on the home for each report of a confirmed member; a non-empty claim code goes into the answer.
	Claim func(ctx context.Context, m Member) string
	// Received runs on the member for a claim code in an answer.
	Received func(ctx context.Context, homeHost, claim string)
}

var licenceHooks atomic.Pointer[LicenceHooks]

// SetLicenceHooks installs the licence hooks; only ee.Register calls it.
func SetLicenceHooks(h LicenceHooks) { licenceHooks.Store(&h) }

func hooks() LicenceHooks {
	if h := licenceHooks.Load(); h != nil {
		return *h
	}
	return LicenceHooks{}
}

func runConfirmed(ctx context.Context, m Member) {
	if h := hooks().Confirmed; h != nil {
		h(context.WithoutCancel(ctx), m)
	}
}

func claimFor(ctx context.Context, m Member) string {
	h := hooks().Claim
	if h == nil {
		return ""
	}
	if c := h(ctx, m); validRandomText(c, secretBytes) {
		return c
	}
	return ""
}

func receiveClaim(ctx context.Context, homeHost, claim string) {
	if h := hooks().Received; h != nil && validRandomText(claim, secretBytes) {
		h(ctx, homeHost, claim)
	}
}
