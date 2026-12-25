package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

var (
	ErrClientGone      = errors.New("client does not exist")
	ErrClientNameTaken = errors.New("client name already exists")
	ErrClientHasUsers  = errors.New("client still has users")
	ErrHostGroupGone   = errors.New("host group does not exist")
	ErrOwnsAPITokens   = errors.New("user owns active API tokens")
	ErrUserLimit       = errors.New("user limit reached")
)

// ClientUserCeiling is every permission a client user can ever hold, whatever their role grants to staff.
func ClientUserCeiling() *models.RolePermission {
	return &models.RolePermission{Role: models.RoleMSPClient, CanViewDashboard: true, CanViewHosts: true, CanViewPackages: true,
		CanManagePatching: true, CanRebootHosts: true, CanManageHosts: true}
}

type HostGroupsTakenError struct{ IDs []string }

func (e *HostGroupsTakenError) Error() string { return "host groups belong to another client" }

type MSPHostGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MSPClient is a client with its host groups. HostCount counts each host in those groups once, shared hosts included.
type MSPClient struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	HostGroups []MSPHostGroup `json:"host_groups"`
	HostCount  int            `json:"host_count"`
	UserCount  int            `json:"user_count"`
}

// MSPConflict is a host in the groups of more than one client, which no client sees.
type MSPConflict struct {
	HostID       string   `json:"host_id"`
	FriendlyName string   `json:"friendly_name"`
	Clients      []string `json:"clients"`
}

type MSPClientUser struct {
	UserID     string `json:"user_id"`
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name"`
	Role       string `json:"role"`
}

type MSPClientsStore struct {
	db database.DBProvider
}

func NewMSPClientsStore(db database.DBProvider) *MSPClientsStore {
	return &MSPClientsStore{db: db}
}

func (s *MSPClientsStore) List(ctx context.Context) ([]MSPClient, error) {
	return listMSPClients(ctx, s.db.DB(ctx).Queries, nil)
}

func listMSPClients(ctx context.Context, q *db.Queries, onlyID *string) ([]MSPClient, error) {
	rows, err := q.ListMSPClients(ctx, onlyID)
	if err != nil {
		return nil, err
	}
	groups, err := q.ListMSPClientGroups(ctx, onlyID)
	if err != nil {
		return nil, err
	}
	byClient := map[string][]MSPHostGroup{}
	for _, g := range groups {
		byClient[g.ClientID] = append(byClient[g.ClientID], MSPHostGroup{ID: g.ID, Name: g.Name})
	}
	out := make([]MSPClient, 0, len(rows))
	for _, r := range rows {
		c := MSPClient{ID: r.ID, Name: r.Name, HostGroups: byClient[r.ID], HostCount: int(r.HostCount), UserCount: int(r.UserCount)}
		if c.HostGroups == nil {
			c.HostGroups = []MSPHostGroup{}
		}
		out = append(out, c)
	}
	return out, nil
}

func oneMSPClient(ctx context.Context, q *db.Queries, id string) (*MSPClient, error) {
	l, err := listMSPClients(ctx, q, &id)
	if err != nil {
		return nil, err
	}
	if len(l) != 1 {
		return nil, ErrClientGone
	}
	return &l[0], nil
}

func (s *MSPClientsStore) Conflicts(ctx context.Context) ([]MSPConflict, error) {
	rows, err := s.db.DB(ctx).Queries.ListMSPGroupConflicts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MSPConflict, 0, len(rows))
	for _, r := range rows {
		out = append(out, MSPConflict{HostID: r.ID, FriendlyName: r.FriendlyName, Clients: r.Clients})
	}
	return out, nil
}

func (s *MSPClientsStore) Users(ctx context.Context) ([]MSPClientUser, error) {
	rows, err := s.db.DB(ctx).Queries.ListMSPClientUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MSPClientUser, 0, len(rows))
	for _, r := range rows {
		out = append(out, MSPClientUser(r))
	}
	return out, nil
}

func (s *MSPClientsStore) User(ctx context.Context, userID string) (*MSPClientUser, error) {
	return mspClientUser(ctx, s.db.DB(ctx).Queries, userID)
}

func mspClientUser(ctx context.Context, q *db.Queries, userID string) (*MSPClientUser, error) {
	r, err := q.GetMSPClientUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u := MSPClientUser(r)
	return &u, nil
}

func (s *MSPClientsStore) Create(ctx context.Context, name string, groupIDs []string, caller CallerExpect, audit AuditEntry) (*MSPClient, error) {
	id := uuid.NewString()
	return s.write(ctx, caller, audit, func(q *db.Queries) (*MSPClient, map[string]any, error) {
		if err := q.CreateMSPClient(ctx, db.CreateMSPClientParams{ID: id, Name: name}); err != nil {
			return nil, nil, err
		}
		if err := mapHostGroups(ctx, q, id, groupIDs); err != nil {
			return nil, nil, err
		}
		c, err := oneMSPClient(ctx, q, id)
		return c, map[string]any{}, err
	})
}

func (s *MSPClientsStore) Update(ctx context.Context, id, name string, groupIDs []string, caller CallerExpect, audit AuditEntry) (*MSPClient, error) {
	return s.write(ctx, caller, audit, func(q *db.Queries) (*MSPClient, map[string]any, error) {
		before, err := lockMSPClient(ctx, q, id)
		if err != nil {
			return nil, nil, err
		}
		if err := q.RenameMSPClient(ctx, db.RenameMSPClientParams{ID: id, Name: name}); err != nil {
			return nil, nil, err
		}
		if err := mapHostGroups(ctx, q, id, groupIDs); err != nil {
			return nil, nil, err
		}
		c, err := oneMSPClient(ctx, q, id)
		return c, map[string]any{"previous_name": before.Name, "previous_host_groups": before.HostGroups}, err
	})
}

// Delete removes a client without users. Its host groups stay and lose their client.
func (s *MSPClientsStore) Delete(ctx context.Context, id string, caller CallerExpect, audit AuditEntry) error {
	_, err := s.write(ctx, caller, audit, func(q *db.Queries) (*MSPClient, map[string]any, error) {
		before, err := lockMSPClient(ctx, q, id)
		if err != nil {
			return nil, nil, err
		}
		return before, map[string]any{}, q.DeleteMSPClient(ctx, id)
	})
	return err
}

func (s *MSPClientsStore) write(ctx context.Context, caller CallerExpect, audit AuditEntry, change func(*db.Queries) (*MSPClient, map[string]any, error)) (*MSPClient, error) {
	var out *MSPClient
	err := adminTx(ctx, s.db, func(q *db.Queries) error {
		if err := lockCaller(ctx, q, caller, "", ""); err != nil {
			return err
		}
		c, meta, err := change(q)
		if err != nil {
			return err
		}
		out = c
		meta["client_id"], meta["client_name"], meta["host_groups"] = c.ID, c.Name, c.HostGroups
		audit.Metadata = meta
		return insertAuditLog(ctx, q, audit)
	})
	if err != nil {
		return nil, mspWriteError(err)
	}
	return out, nil
}

func lockMSPClient(ctx context.Context, q *db.Queries, id string) (*MSPClient, error) {
	if _, err := q.GetMSPClientForUpdate(ctx, id); err != nil {
		return nil, mspClientGone(err)
	}
	return oneMSPClient(ctx, q, id)
}

func mspClientGone(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrClientGone
	}
	return err
}

func mapHostGroups(ctx context.Context, q *db.Queries, clientID string, groupIDs []string) error {
	if groupIDs == nil {
		groupIDs = []string{}
	}
	if err := q.RemoveMSPClientGroupsExcept(ctx, db.RemoveMSPClientGroupsExceptParams{ClientID: clientID, Keep: groupIDs}); err != nil {
		return err
	}
	if err := q.AddMSPClientGroups(ctx, db.AddMSPClientGroupsParams{GroupIds: groupIDs, ClientID: clientID}); err != nil {
		return err
	}
	taken, err := q.ListGroupsOfOtherMSPClients(ctx, db.ListGroupsOfOtherMSPClientsParams{GroupIds: groupIDs, ClientID: clientID})
	if err != nil {
		return err
	}
	if len(taken) > 0 {
		return &HostGroupsTakenError{IDs: taken}
	}
	return nil
}

func mspWriteError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.ConstraintName {
	case "msp_clients_name_key":
		return ErrClientNameTaken
	case "msp_client_groups_host_group_id_fkey":
		return ErrHostGroupGone
	case "msp_client_users_client_id_fkey":
		return ErrClientHasUsers
	}
	return err
}

func (s *UsersStore) CreateClientUser(ctx context.Context, u *models.User, clientID, role string, maxUsers *int, caller CallerExpect, audit AuditEntry) (*MSPClientUser, error) {
	u.Role = models.RoleMSPClient
	var out *MSPClientUser
	err := s.inAdminTx(ctx, func(q *db.Queries) error {
		if err := lockGrant(ctx, q, caller, "", role); err != nil {
			return err
		}
		if maxUsers != nil {
			n, err := q.CountUsers(ctx)
			if err != nil {
				return err
			}
			if n >= int64(*maxUsers) {
				return ErrUserLimit
			}
		}
		if _, err := q.GetMSPClientForShare(ctx, clientID); err != nil {
			return mspClientGone(err)
		}
		if err := q.CreateUser(ctx, userParams(u, EmailSetByAdmin)); err != nil {
			if IsUserIdentityConflict(err) {
				return ErrUsernameOrEmailTaken
			}
			return err
		}
		var err error
		out, err = saveClientUser(ctx, q, u.ID, clientID, role, audit, map[string]any{"username": u.Username})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func saveClientUser(ctx context.Context, q *db.Queries, userID, clientID, role string, audit AuditEntry, meta map[string]any) (*MSPClientUser, error) {
	if err := q.SaveMSPClientUser(ctx, db.SaveMSPClientUserParams{UserID: userID, ClientID: clientID, Role: role}); err != nil {
		return nil, err
	}
	out, err := mspClientUser(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	meta["client_id"], meta["client_name"], meta["role"] = out.ClientID, out.ClientName, out.Role
	audit.TargetUserID, audit.Metadata = userID, meta
	return out, insertAuditLog(ctx, q, audit)
}

// SetClientUser gives a user a client and the role they hold there. A staff user, told apart by act.Expect.Role,
// loses their sessions, trusted devices, calendar feeds, MCP grants and account link in the same transaction.
func (s *UsersStore) SetClientUser(ctx context.Context, userID string, act AdminAct, clientID, role string, audit AuditEntry) (*MSPClientUser, error) {
	wasStaff := act.Expect.Role != models.RoleMSPClient
	revoke := AccessRevocation{Sessions: wasStaff, TrustedDevices: wasStaff, AccountLink: wasStaff, By: &act,
		MCP: MCPAuditEntry{ActorID: act.Caller.ID, Detail: "role_changed", IP: act.Caller.IP}}
	var out *MSPClientUser
	err := s.revoking(ctx, userID, revoke, func(q *db.Queries) error {
		if err := lockGrant(ctx, q, act.Caller, act.Expect.Role, role); err != nil {
			return err
		}
		if _, err := q.GetMSPClientForShare(ctx, clientID); err != nil {
			return mspClientGone(err)
		}
		meta := map[string]any{}
		if wasStaff {
			meta["previous_role"] = act.Expect.Role
			tokens, err := q.ListActiveTokensCreatedByUser(ctx, &userID)
			if err != nil {
				return err
			}
			if len(tokens) > 0 {
				return ErrOwnsAPITokens
			}
			if err := s.moveRole(ctx, q, userID, act.Caller.ID, models.RoleMSPClient); err != nil {
				return err
			}
		} else {
			before, err := mspClientUser(ctx, q, userID)
			if err != nil {
				return err
			}
			if before != nil {
				meta["previous_client_id"], meta["previous_client_name"], meta["previous_role"] = before.ClientID, before.ClientName, before.Role
			}
		}
		var err error
		out, err = saveClientUser(ctx, q, userID, clientID, role, audit, meta)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReleaseClientUser turns a client user into a staff user with role and ends their sessions.
func (s *UsersStore) ReleaseClientUser(ctx context.Context, userID string, act AdminAct, role string, audit AuditEntry) error {
	if act.Expect.Role != models.RoleMSPClient || role == models.RoleMSPClient {
		return ErrReservedRole
	}
	revoke := AccessRevocation{Sessions: true, By: &act, MCP: MCPAuditEntry{ActorID: act.Caller.ID, Detail: "role_changed", IP: act.Caller.IP}}
	return s.revoking(ctx, userID, revoke, func(q *db.Queries) error {
		if err := lockGrant(ctx, q, act.Caller, act.Expect.Role, role); err != nil {
			return err
		}
		meta := map[string]any{"role": role}
		before, err := mspClientUser(ctx, q, userID)
		if err != nil {
			return err
		}
		if before != nil {
			meta["client_id"], meta["client_name"], meta["previous_role"] = before.ClientID, before.ClientName, before.Role
		}
		if err := q.DeleteMSPClientUser(ctx, userID); err != nil {
			return err
		}
		if err := s.moveRole(ctx, q, userID, act.Caller.ID, role); err != nil {
			return err
		}
		audit.TargetUserID, audit.Metadata = userID, meta
		return insertAuditLog(ctx, q, audit)
	})
}

func (s *UsersStore) moveRole(ctx context.Context, q *db.Queries, userID, actorID, role string) error {
	if err := q.SetAuditActor(ctx, actorID); err != nil {
		return err
	}
	before, err := q.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	after, err := q.UpdateUserAdminFields(ctx, db.UpdateUserAdminFieldsParams{ID: userID, Role: &role})
	if err != nil {
		return err
	}
	return s.adminsRemain(ctx, q, before, after)
}
