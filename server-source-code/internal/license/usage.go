package license

import (
	"context"
	"net/http"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Usage is what one context uses of the licence.
type Usage struct {
	ActiveHosts30d  int            `json:"active_30d"`
	TotalHosts      int            `json:"total"`
	ActiveUsers     int            `json:"users"`
	Outdated        int            `json:"outdated"`
	Security        int            `json:"security"`
	SecurityUpdates int            `json:"security_updates"`
	ByPlatform      map[string]int `json:"platforms"`
	Limits          map[string]int `json:"limits"`
	Alone           map[string]int `json:"alone,omitempty"`
}

func (u *Usage) Add(o Usage) {
	u.ActiveHosts30d += o.ActiveHosts30d
	u.TotalHosts += o.TotalHosts
	u.ActiveUsers += o.ActiveUsers
	u.Outdated += o.Outdated
	u.Security += o.Security
	u.SecurityUpdates += o.SecurityUpdates
	u.ByPlatform = added(u.ByPlatform, o.ByPlatform)
	u.Limits = added(u.Limits, o.Limits)
	u.Alone = added(u.Alone, o.Alone)
}

func added(sum, more map[string]int) map[string]int {
	if sum == nil && len(more) > 0 {
		sum = map[string]int{}
	}
	for k, n := range more {
		sum[k] += n
	}
	return sum
}

// CountUsage counts the context whose database d is.
func CountUsage(ctx context.Context, d *database.DB) (Usage, error) {
	st := store.NewLicenseStore(d)
	hosts, err := st.Usage(ctx)
	if err != nil {
		return Usage{}, err
	}
	updates, err := d.Queries.CountFleetHosts(ctx)
	if err != nil {
		return Usage{}, err
	}
	u := Usage{ActiveHosts30d: hosts.ActiveHosts30d, TotalHosts: hosts.TotalHosts, ActiveUsers: hosts.ActiveUsers, ByPlatform: hosts.ByPlatform,
		Outdated: int(updates.Outdated), Security: int(updates.Security), SecurityUpdates: int(updates.SecurityUpdates), Limits: map[string]int{}, Alone: map[string]int{}}
	err = st.Read(ctx, func(tx store.SeatTx) error {
		for _, l := range registeredLimits() {
			if l.Usage == nil {
				continue
			}
			n, err := l.Usage(ctx, tx)
			if err != nil {
				return err
			}
			u.Limits[l.Key] = n
			if l.Alone == nil {
				continue
			}
			if u.Alone[l.Key], err = l.Alone.Usage(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	})
	return u, err
}

// Shared makes main's licence count for every context of a server with workspaces.
type Shared interface {
	// Elsewhere adds up what every context uses except ctx's own. Without wait it returns the last known use at once.
	Elsewhere(ctx context.Context, wait bool) (Usage, error)
	// Holder is ctx as the context that has the licence.
	Holder(ctx context.Context) context.Context
	// Withhold removes from e what ctx's context must not have.
	Withhold(ctx context.Context, e Entitlements)
}

// ServeWorkspaces makes main's licence the only one on a server with workspaces. It must run before the first request or
// job. An engine that is not Shared stops the start: each workspace would use a licence of its own.
func (s *Service) ServeWorkspaces(ws hostctx.Workspaces) {
	if ws != nil && s.shared == nil {
		s.shared = ws.(Shared)
	}
}

// Elsewhere is what the other contexts on this server use of the same licence. It is empty without workspaces.
func (s *Service) Elsewhere(ctx context.Context) (Usage, error) { return s.countElsewhere(ctx, true) }

// KnownElsewhere is Elsewhere for a page: it does not wait for the databases of the workspaces.
func (s *Service) KnownElsewhere(ctx context.Context) (Usage, error) {
	return s.countElsewhere(ctx, false)
}

func (s *Service) countElsewhere(ctx context.Context, wait bool) (Usage, error) {
	if s == nil || s.shared == nil {
		return Usage{}, nil
	}
	return s.shared.Elsewhere(ctx, wait)
}

// elsewhereFor is Elsewhere when one of limits is in the licence, so that a host without a limit waits for no other database.
func (s *Service) elsewhereFor(ctx context.Context, e Entitlements, limits []LimitInfo) (Usage, error) {
	for _, l := range limits {
		_, capped := e.Limits[l.Key]
		if !capped && l.Combined != nil {
			_, capped = e.Limits[l.Combined.Key]
		}
		if capped {
			return s.Elsewhere(ctx)
		}
	}
	return Usage{}, nil
}

// holder is the context whose licence counts in ctx: main on a server with workspaces, else ctx itself.
func (s *Service) holder(ctx context.Context, host string) (context.Context, string) {
	if s.shared == nil {
		return ctx, host
	}
	return s.shared.Holder(ctx), ""
}

// entry is nil in a workspace: its entry holds no plan.
func (s *Service) entry(ctx context.Context) *hostctx.Entry {
	if s.shared != nil {
		return nil
	}
	return hostctx.EntryFromContext(ctx)
}

func (s *Service) merged(ctx context.Context, entry *hostctx.Entry, v Verified) Entitlements {
	e := merge(entry, v)
	if s.shared != nil {
		s.shared.Withhold(ctx, e)
	}
	return e
}

func inWorkspace(ctx context.Context) bool { return hostctx.KindOf(ctx) == hostctx.KindWorkspace }

func managedElsewhere() *FlowError {
	return flowErr(http.StatusForbidden, "license_managed", "The licence of this workspace is managed by whoever runs the server")
}

// Provider is the name on main's licence, the only thing a workspace is told about it besides its modules.
func (s *Service) Provider(ctx context.Context) *string {
	v := s.verified(ctx, hostctx.TenantHostKey(ctx))
	if v.Payload == nil || v.State == StateInvalid || v.Payload.Customer == "" {
		return nil
	}
	return &v.Payload.Customer
}
