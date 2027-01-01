package store

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// HostGroupsStore provides host group access.
type HostGroupsStore struct {
	db database.DBProvider
}

// NewHostGroupsStore creates a new host groups store.
func NewHostGroupsStore(db database.DBProvider) *HostGroupsStore {
	return &HostGroupsStore{db: db}
}

// List returns all host groups.
func (s *HostGroupsStore) List(ctx context.Context) ([]models.HostGroup, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListHostGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.HostGroup, len(rows))
	for i := range rows {
		out[i] = dbHostGroupToModelFull(rows[i])
	}
	return out, nil
}

// ListWithHostCount returns all host groups with host count (for settings UI).
func (s *HostGroupsStore) ListWithHostCount(ctx context.Context) ([]db.ListHostGroupsWithHostCountRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListHostGroupsWithHostCount(ctx)
}

// GetByID returns a host group by ID.
func (s *HostGroupsStore) GetByID(ctx context.Context, id string) (*models.HostGroup, error) {
	d := s.db.DB(ctx)
	h, err := d.Queries.GetHostGroupByID(ctx, id)
	if err != nil {
		return nil, err
	}
	out := dbHostGroupToModelFull(h)
	return &out, nil
}

// Existing returns which of ids are host groups.
func (s *HostGroupsStore) Existing(ctx context.Context, ids []string) ([]string, error) {
	return s.db.DB(ctx).Queries.ExistingHostGroupIDs(ctx, ids)
}

// Names returns the names of the groups in ids that exist.
func (s *HostGroupsStore) Names(ctx context.Context, ids []string) ([]string, error) {
	return s.db.DB(ctx).Queries.HostGroupNames(ctx, ids)
}

// Create creates a new host group.
func (s *HostGroupsStore) Create(ctx context.Context, g *models.HostGroup) error {
	d := s.db.DB(ctx)
	if g.ID == "" {
		g.ID = uuid.New().String()
	}
	now := time.Now()
	g.CreatedAt = now
	g.UpdatedAt = now
	arg := db.CreateHostGroupParams{
		ID:          g.ID,
		Name:        g.Name,
		Description: g.Description,
		Color:       g.Color,
		CreatedAt:   pgtime.From(now),
		UpdatedAt:   pgtime.From(now),
	}
	return HostGroups.Write(ctx, d, g.ID, func(q *db.Queries) error { return q.CreateHostGroup(ctx, arg) })
}

// Update updates a host group.
func (s *HostGroupsStore) Update(ctx context.Context, g *models.HostGroup) error {
	d := s.db.DB(ctx)
	g.UpdatedAt = time.Now()
	arg := db.UpdateHostGroupParams{
		Name:        g.Name,
		Description: g.Description,
		Color:       g.Color,
		UpdatedAt:   pgtime.From(g.UpdatedAt),
		ID:          g.ID,
	}
	return HostGroups.Write(ctx, d, g.ID, func(q *db.Queries) error { return q.UpdateHostGroup(ctx, arg) })
}

// Delete deletes a host group.
func (s *HostGroupsStore) Delete(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.DeleteHostGroup(ctx, id)
}

// DeleteChecked deletes a host group with the policy write check run before and after.
func (s *HostGroupsStore) DeleteChecked(ctx context.Context, id string, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		return q.DeleteHostGroup(ctx, id)
	})
}

// GetHostIDs returns host IDs in a group.
func (s *HostGroupsStore) GetHostIDs(ctx context.Context, groupID string) ([]string, error) {
	d := s.db.DB(ctx)
	return d.Queries.GetHostIDsByGroup(ctx, groupID)
}
