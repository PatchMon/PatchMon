package accountlink

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type memJoin struct {
	store.AccountLinkEnrolment
	// waits are ids the portal may still have open; true is one it told us about.
	waits map[string]memWait
	gone  bool
}

type memWait struct {
	client string
	until  time.Time
	known  bool
}

func (c *memContext) join(userID string) *memJoin {
	if c.joins[userID] == nil {
		c.joins[userID] = &memJoin{gone: true, waits: map[string]memWait{}}
	}
	return c.joins[userID]
}

func (j *memJoin) keep() {
	if j.gone {
		return
	}
	w := memWait{client: j.ClientID, until: time.Now().Add(14 * 24 * time.Hour)}
	if j.Status == store.AccountLinkAwaitingOwner {
		w.until, w.known = j.ExpiresAt, true
	}
	for id, old := range j.waits {
		old.known = old.known && !j.Unresolved
		j.waits[id] = old
	}
	j.waits[j.EnrolmentID] = w
}

func (m *memStore) Enrolment(ctx context.Context, userID string) (out *store.AccountLinkEnrolment, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if e := c.join(userID); !e.gone {
			v := e.AccountLinkEnrolment
			out = &v
		}
		return nil
	})
	return
}

func (m *memStore) EarlierWait(ctx context.Context, userID string) (out *store.AccountLinkEnrolment, err error) {
	err = m.with(ctx, func(c *memContext) error {
		for id, w := range c.join(userID).waits {
			if w.known {
				out = &store.AccountLinkEnrolment{UserID: userID, EnrolmentID: id, Status: store.AccountLinkAwaitingOwner, ExpiresAt: w.until}
			}
		}
		return nil
	})
	return
}

func (m *memStore) SaveEnrolment(ctx context.Context, e store.AccountLinkEnrolment, _ store.AccountLinkExpect, audit store.AuditEntry) error {
	if m.duringSave != nil {
		m.duringSave()
	}
	return m.with(ctx, func(c *memContext) error {
		if c.saveErr != nil {
			return c.saveErr
		}
		j := c.join(e.UserID)
		j.keep()
		j.AccountLinkEnrolment, j.gone = e, false
		c.audits = append(c.audits, audit)
		return nil
	})
}

func (m *memStore) editJoin(ctx context.Context, userID, id string, fn func(*memJoin)) (ok bool, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if e := c.join(userID); !e.gone && e.EnrolmentID == id && e.Status == store.AccountLinkEnrolling {
			fn(e)
			ok = true
		}
		return nil
	})
	return
}

func (m *memStore) SetEnrolmentExpiry(ctx context.Context, userID, id string, until time.Time) (bool, error) {
	return m.editJoin(ctx, userID, id, func(e *memJoin) { e.ExpiresAt = until })
}

func (m *memStore) SetEnrolmentUnresolved(ctx context.Context, userID, id string, unresolved bool) (bool, error) {
	if fn := m.beforeCode; fn != nil && unresolved {
		m.beforeCode = nil
		fn(ctx)
	}
	return m.editJoin(ctx, userID, id, func(e *memJoin) { e.Unresolved = unresolved })
}

func (m *memStore) SetEnrolmentWaiting(ctx context.Context, userID, id string, until time.Time) (bool, error) {
	if err := m.with(ctx, func(c *memContext) error { return c.saveErr }); err != nil {
		return false, err
	}
	return m.editJoin(ctx, userID, id, func(e *memJoin) {
		e.Status, e.ExpiresAt, e.Unresolved = store.AccountLinkAwaitingOwner, until, false
		clear(e.waits)
	})
}

func (m *memStore) queueCancel(c *memContext, clientID, userID, id string) {
	c.nextID++
	c.outbox = append(c.outbox, store.AccountLinkRevocation{ID: c.nextID, ClientID: clientID, UserID: userID, EnrolmentID: id, CreatedAt: time.Now()})
}

func (m *memStore) dropJoin(c *memContext, userID string) {
	e := c.join(userID)
	if !e.gone {
		m.queueCancel(c, e.ClientID, userID, e.EnrolmentID)
	}
	for id, w := range e.waits {
		m.queueCancel(c, w.client, userID, id)
	}
	delete(c.joins, userID)
}

func (m *memStore) KeepEnrolment(ctx context.Context, userID, id string) error {
	return m.with(ctx, func(c *memContext) error {
		if e := c.join(userID); !e.gone && e.EnrolmentID == id {
			e.keep()
			e.gone = true
		}
		return nil
	})
}

func (m *memStore) WithdrawEnrolments(ctx context.Context, userID string) error {
	return m.with(ctx, func(c *memContext) error { m.dropJoin(c, userID); return nil })
}

func (m *memStore) QueueEnrolmentCancel(ctx context.Context, clientID, userID, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.with(ctx, func(c *memContext) error { m.queueCancel(c, clientID, userID, id); return nil })
}

func (m *memStore) SaveEnrolledLink(ctx context.Context, l store.AccountLinkUser, x store.AccountLinkExpect, id string, audits ...store.AuditEntry) (string, error) {
	if err := m.with(ctx, func(c *memContext) error {
		if e := c.join(l.UserID); c.saveErr == nil && (e.gone || e.EnrolmentID != id || e.Status != store.AccountLinkEnrolling) {
			return store.ErrAccountLinkUserChanged
		}
		return nil
	}); err != nil {
		return "", err
	}
	key, err := m.SaveLink(ctx, l, x, audits[0])
	if err != nil {
		return "", err
	}
	return key, m.with(ctx, func(c *memContext) error {
		m.dropJoin(c, l.UserID)
		c.audits = append(c.audits, audits[1:]...)
		return nil
	})
}

// Joining switches joining with an emailed code on.
func (f *TestFixture) Joining() { f.s.cfg.Joining = true }

// AccountChanged is what the database does when the user's email changes, or they are deactivated or deleted.
func (f *TestFixture) AccountChanged(ctx context.Context, userID string) {
	f.accountChanged(ctx, userID)
}

func (f *fixture) accountChanged(ctx context.Context, userID string) {
	_ = f.st.DeleteLink(ctx, userID)
	f.edit(ctx, func(c *memContext) { f.st.dropJoin(c, userID) })
}

// FailSaves makes every save fail with err; nil makes them work again.
func (f *TestFixture) FailSaves(ctx context.Context, err error) {
	f.edit(ctx, func(c *memContext) { c.saveErr = err })
}

// Redis is everything the feature has stored there.
func (f *TestFixture) Redis() string { return f.redis.Dump() }

// BeforeCode runs fn once, right before a code would go to the portal.
func (f *TestFixture) BeforeCode(fn func(context.Context)) { f.st.beforeCode = fn }
