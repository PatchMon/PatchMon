package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	countFresh   = time.Minute
	countRetry   = 5 * time.Minute
	countLimit   = 8 * time.Second
	oneCountTime = 3 * time.Second
)

// counter adds up what the contexts of this server use of main's licence.
type counter struct {
	svc    *service
	flight singleflight.Group
	now    func() time.Time

	mu      sync.Mutex
	failed  map[string]time.Time
	main    license.Usage
	mainsAt time.Time
}

// Elsewhere counts for the licence of a server with workspaces. A workspace that cannot be read counts with its last known use.
func Elsewhere(d *database.DB, ws *engine.Workspaces, log *slog.Logger) engine.ElsewhereFunc {
	if ws == nil {
		return nil
	}
	return newCounter(&service{ws: ws, db: d, log: log}).elsewhere
}

func newCounter(s *service) *counter {
	return &counter{svc: s, now: time.Now, failed: map[string]time.Time{}}
}

func (c *counter) elsewhere(ctx context.Context, own string, wait bool) (license.Usage, error) {
	each, err := c.workspaces(ctx, wait)
	if err != nil {
		return license.Usage{}, err
	}
	var sum license.Usage
	for id, u := range each {
		if id != own {
			sum.Add(u)
		}
	}
	if own != "" {
		u, err := c.mains(ctx)
		if err != nil {
			return license.Usage{}, err
		}
		sum.Add(u)
	}
	return sum, nil
}

func (c *counter) mains(ctx context.Context) (license.Usage, error) {
	c.mu.Lock()
	u, at := c.main, c.mainsAt
	c.mu.Unlock()
	if c.fresh(at) {
		return u, nil
	}
	u, err := license.CountUsage(hostctx.WithMain(ctx, c.svc.ws), c.svc.db)
	if err == nil {
		c.mu.Lock()
		c.main, c.mainsAt = u, c.now()
		c.mu.Unlock()
	}
	return u, err
}

func (c *counter) fresh(at time.Time) bool {
	age := c.now().Sub(at)
	return age >= 0 && age < countFresh
}

// workspaces returns the last known counts at once unless wait is set, so that no page of main waits for the database of a workspace.
func (c *counter) workspaces(ctx context.Context, wait bool) (map[string]license.Usage, error) {
	known, due, err := c.known(ctx)
	if err != nil || len(due) == 0 {
		return known, err
	}
	done := c.flight.DoChan("", func() (any, error) {
		ctx, cancel := context.WithTimeout(hostctx.WithMain(context.WithoutCancel(ctx), c.svc.ws), countLimit)
		defer cancel()
		known, due, err := c.known(ctx)
		if err == nil {
			c.count(ctx, known, due)
		}
		return known, err
	})
	if !wait {
		return known, nil
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-done:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(map[string]license.Usage), nil
	}
}

func (c *counter) known(ctx context.Context) (known map[string]license.Usage, due []db.MspWorkspace, err error) {
	rows, err := c.svc.db.Queries.ListWorkspaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	known = map[string]license.Usage{}
	for _, row := range rows {
		if row.State != active && row.State != suspended && row.State != deleting {
			continue
		}
		last, fresh := c.last(row)
		known[row.ID] = last
		if row.State != deleting && !fresh && !c.failedLately(row.ID) {
			due = append(due, row)
		}
	}
	return known, due, nil
}

func (c *counter) count(ctx context.Context, known map[string]license.Usage, due []db.MspWorkspace) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, readAhead)
	for _, row := range due {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			u, err := c.recount(ctx, row)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				c.svc.log.Warn("a workspace cannot be counted for the licence; its last known hosts count", "workspace_id", row.ID, "address", row.Address,
					"counted_at", stamp(row.CountedAt), "hosts", known[row.ID].TotalHosts, "error", err)
				return
			}
			known[row.ID] = u
		})
	}
	wg.Wait()
}

func (c *counter) last(row db.MspWorkspace) (u license.Usage, fresh bool) {
	u, ok := lastUsage(row)
	return u, ok && c.fresh(row.CountedAt.Time)
}

func lastUsage(row db.MspWorkspace) (u license.Usage, ok bool) {
	if !row.CountedAt.Valid || json.Unmarshal(row.Usage, &u) != nil {
		return license.Usage{}, false
	}
	return u, true
}

func (c *counter) failedLately(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.failed[id]
	return ok && c.now().Sub(at) < countRetry
}

func (c *counter) recount(ctx context.Context, row db.MspWorkspace) (license.Usage, error) {
	ctx, cancel := context.WithTimeout(ctx, oneCountTime)
	defer cancel()
	u, err := c.read(ctx, row)
	now := c.now()
	c.mu.Lock()
	if delete(c.failed, row.ID); err != nil {
		c.failed[row.ID] = now
	}
	c.mu.Unlock()
	if err != nil {
		return u, err
	}
	b, _ := json.Marshal(u)
	if err := c.svc.db.Queries.SetWorkspaceUsage(ctx, db.SetWorkspaceUsageParams{ID: row.ID, Usage: b, CountedAt: pgtime.FromPtrTz(&now)}); err != nil {
		c.svc.log.Warn("the count of a workspace was not stored", "workspace_id", row.ID, "error", err)
	}
	return u, nil
}

// read opens a connection of its own to a workspace that is not served, such as a suspended one.
func (c *counter) read(ctx context.Context, row db.MspWorkspace) (license.Usage, error) {
	if row.State == active {
		d, done, err := c.svc.openDatabase(ctx, row)
		if err == nil {
			defer done()
			return license.CountUsage(ctx, d)
		}
		if errors.Is(err, hostctx.ErrUpgrading) {
			return license.Usage{}, err
		}
	}
	enc, err := util.NewEncryption()
	if err != nil {
		return license.Usage{}, err
	}
	url, err := databaseURL(c.svc.ws.Config().DatabaseURL, row.DatabaseName, row.PasswordEnc, enc)
	if err != nil {
		return license.Usage{}, err
	}
	d, err := database.NewFromURL(ctx, url, 1, 0, c.svc.ws.Config())
	if err != nil {
		return license.Usage{}, err
	}
	defer d.Close()
	return license.CountUsage(ctx, d)
}
