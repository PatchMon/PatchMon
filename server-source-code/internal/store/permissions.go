package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/google/uuid"
)

// PermissionsStore provides role permissions access.
type PermissionsStore struct {
	db database.DBProvider
}

// NewPermissionsStore creates a new permissions store.
func NewPermissionsStore(db database.DBProvider) *PermissionsStore {
	return &PermissionsStore{db: db}
}

// PermissionsStoreOn reads through q, for a check inside another store's transaction.
func PermissionsStoreOn(q *db.Queries) *PermissionsStore {
	return &PermissionsStore{db: fixedDB{&database.DB{Queries: q}}}
}

// GetByRole returns permissions for a role.
func (s *PermissionsStore) GetByRole(ctx context.Context, role string) (*models.RolePermission, error) {
	d := s.db.DB(ctx)
	r, err := d.Queries.GetRolePermissions(ctx, role)
	if err != nil {
		return nil, err
	}
	out := dbRolePermissionToModel(r)
	return &out, nil
}

// ListRoles returns all roles.
func (s *PermissionsStore) ListRoles(ctx context.Context) ([]models.RolePermission, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]models.RolePermission, len(rows))
	for i := range rows {
		out[i] = dbRolePermissionToModel(rows[i])
	}
	return out, nil
}

// CountRoles returns how many roles there are.
func (s *PermissionsStore) CountRoles(ctx context.Context) (int, error) {
	var n int
	err := s.db.DB(ctx).RawQueryRow(ctx, `SELECT COUNT(*) FROM role_permissions`).Scan(&n)
	return n, err
}

// UpsertRole creates or updates role permissions.
func (s *PermissionsStore) UpsertRole(ctx context.Context, p *models.RolePermission) error {
	existing, _ := s.GetByRole(ctx, p.Role)
	_, err := s.db.DB(ctx).Queries.UpsertRolePermissions(ctx, upsertRoleParams(p, existing))
	return err
}

func upsertRoleParams(p, existing *models.RolePermission) db.UpsertRolePermissionsParams {
	id := uuid.New().String()
	if existing != nil {
		id = existing.ID
	}
	return db.UpsertRolePermissionsParams{
		ID:                      id,
		Role:                    p.Role,
		CanViewDashboard:        p.CanViewDashboard,
		CanViewHosts:            p.CanViewHosts,
		CanManageHosts:          p.CanManageHosts,
		CanViewPackages:         p.CanViewPackages,
		CanManagePackages:       p.CanManagePackages,
		CanViewUsers:            p.CanViewUsers,
		CanManageUsers:          p.CanManageUsers,
		CanManageSuperusers:     p.CanManageSuperusers,
		CanViewReports:          p.CanViewReports,
		CanExportData:           p.CanExportData,
		CanManageSettings:       p.CanManageSettings,
		CanManageNotifications:  p.CanManageNotifications,
		CanViewNotificationLogs: p.CanViewNotificationLogs,
		CanManagePatching:       p.CanManagePatching,
		CanManageCompliance:     p.CanManageCompliance,
		CanManageDocker:         p.CanManageDocker,
		CanManageAlerts:         p.CanManageAlerts,
		CanManageAutomation:     p.CanManageAutomation,
		CanUseRemoteAccess:      p.CanUseRemoteAccess,
		CanManageBilling:        p.CanManageBilling,
		CanManageLicense:        p.CanManageLicense,
		CanRebootHosts:          p.CanRebootHosts,
		CanManagePolicies:       p.CanManagePolicies,
		CanManageApprovalRules:  p.CanManageApprovalRules,
		CanViewCalendar:         p.CanViewCalendar,
		CanSubscribeCalendar:    p.CanSubscribeCalendar,
		CanUseSupport:           p.CanUseSupport,
		CanViewFleet:            p.CanViewFleet,
		CanManageFleet:          p.CanManageFleet,
	}
}

// ListUserIDsByRole returns the IDs of every user with the given role.
func (s *PermissionsStore) ListUserIDsByRole(ctx context.Context, role string) ([]string, error) {
	return s.db.DB(ctx).Queries.ListUserIDsByRole(ctx, role)
}
