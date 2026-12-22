package accountlink

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type memJoin struct {
	store.AccountLinkEnrolment
	earlier string
}

func (m *memStore) Enrolment(ctx context.Context, userID string) (out *store.AccountLinkEnrolment, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if e := c.joins[userID]; e != nil {
			v := e.AccountLinkEnrolment
			out = &v
		}
		return nil
	})
	return
}

func (m *memStore) SaveEnrolment(ctx context.Context, e store.AccountLinkEnrolment, _ store.AccountLinkExpect, audit store.AuditEntry) error {
	return m.with(ctx, func(c *memContext) error {
		if c.saveErr != nil {
			return c.saveErr
		}
		next := &memJoin{AccountLinkEnrolment: e}
		if old := c.joins[e.UserID]; old != nil {
			next.earlier = old.earlier
			if old.Status == store.AccountLinkAwaitingOwner {
				next.earlier = old.EnrolmentID
			}
		}
		c.joins[e.UserID] = next
		c.audits = append(c.audits, audit)
		return nil
	})
}

func (m *memStore) setJoin(ctx context.Context, userID, id, status string, until time.Time) (ok bool, err error) {
	err = m.with(ctx, func(c *memContext) error {
		if e := c.joins[userID]; e != nil && e.EnrolmentID == id && e.Status == store.AccountLinkEnrolling {
			e.Status, e.ExpiresAt, ok = status, until, true
			if status == store.AccountLinkAwaitingOwner {
				e.earlier = ""
			}
		}
		return nil
	})
	return
}

func (m *memStore) SetEnrolmentExpiry(ctx context.Context, userID, id string, until time.Time) (bool, error) {
	return m.setJoin(ctx, userID, id, store.AccountLinkEnrolling, until)
}

func (m *memStore) SetEnrolmentWaiting(ctx context.Context, userID, id string, until time.Time) (bool, error) {
	return m.setJoin(ctx, userID, id, store.AccountLinkAwaitingOwner, until)
}

func (m *memStore) queueCancel(c *memContext, clientID, userID, id string) {
	c.nextID++
	c.outbox = append(c.outbox, store.AccountLinkRevocation{ID: c.nextID, ClientID: clientID, UserID: userID, EnrolmentID: id, CreatedAt: time.Now()})
}

func (m *memStore) dropJoin(c *memContext, userID string) {
	if e := c.joins[userID]; e != nil {
		m.queueCancel(c, e.ClientID, userID, e.EnrolmentID)
		if e.earlier != "" {
			m.queueCancel(c, e.ClientID, userID, e.earlier)
		}
		delete(c.joins, userID)
	}
}

func (m *memStore) EndEnrolment(ctx context.Context, userID, id string) error {
	return m.with(ctx, func(c *memContext) error {
		if e := c.joins[userID]; e != nil && e.EnrolmentID == id {
			m.dropJoin(c, userID)
		}
		return nil
	})
}

func (m *memStore) QueueEnrolmentCancel(ctx context.Context, clientID, userID, id string) error {
	return m.with(ctx, func(c *memContext) error { m.queueCancel(c, clientID, userID, id); return nil })
}

func (m *memStore) SaveEnrolledLink(ctx context.Context, l store.AccountLinkUser, x store.AccountLinkExpect, id string, audits ...store.AuditEntry) (string, error) {
	if err := m.with(ctx, func(c *memContext) error {
		if e := c.joins[l.UserID]; c.saveErr == nil && (e == nil || e.EnrolmentID != id || e.Status != store.AccountLinkEnrolling) {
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
