package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// These make a store a database.DBProvider, for a caller that asks how large an answer will be.

func (s *AutoEnrollmentStore) DB(ctx context.Context) *database.DB { return s.db.DB(ctx) }
func (s *ComplianceStore) DB(ctx context.Context) *database.DB     { return s.db.DB(ctx) }
func (s *HostsStore) DB(ctx context.Context) *database.DB          { return s.db.DB(ctx) }
func (s *PoliciesStore) DB(ctx context.Context) *database.DB       { return s.db.DB(ctx) }
func (s *RepositoriesStore) DB(ctx context.Context) *database.DB   { return s.db.DB(ctx) }
func (s *HostGroupsStore) DB(ctx context.Context) *database.DB     { return s.db.DB(ctx) }
func (s *PermissionsStore) DB(ctx context.Context) *database.DB    { return s.db.DB(ctx) }
