package msp

import (
	"context"
	"errors"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var (
	errClientGone      = errors.New("client does not exist")
	errClientNameTaken = errors.New("client name already exists")
	errClientHasUsers  = errors.New("client still has users")
	errHostGroupGone   = errors.New("host group does not exist")
	errOwnsAPITokens   = errors.New("user owns active API tokens")
	errUserLimit       = errors.New("user limit reached")
	errNeedsPolicies   = errors.New("the maintenance window switch needs can_manage_policies")
)

type hostGroupsTakenError struct{ IDs []string }

func (e *hostGroupsTakenError) Error() string { return "host groups belong to another client" }

type hostGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// client is a client with its host groups. HostCount is the hosts its users can see, ConflictCount the ones another client also has.
type client struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	HostGroups    []hostGroup `json:"host_groups"`
	HostCount     int         `json:"host_count"`
	ConflictCount int         `json:"conflict_count"`
	UserCount     int         `json:"user_count"`
	// ActOutsideWindow lets the client's users patch and reboot while a host's policy window is closed.
	ActOutsideWindow bool `json:"act_outside_window"`
}

// listedClient adds the totals of the hosts that belong to this client only.
type listedClient struct {
	client
	Active30d int32 `json:"active_30d"`
	Outdated  int32 `json:"outdated"`
	Security  int32 `json:"security"`
}

// conflict is a host in the groups of more than one client, which no client sees.
type conflict struct {
	HostID       string   `json:"host_id"`
	FriendlyName string   `json:"friendly_name"`
	Clients      []string `json:"clients"`
}

type clientUser struct {
	UserID     string `json:"user_id"`
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name"`
	Role       string `json:"role"`
	// MayAct lets the user patch and reboot as far as their role allows.
	MayAct bool `json:"may_act"`
}

// listedUser is a client user, or an account that no one has assigned yet when ClientID is nil.
type listedUser struct {
	UserID     string  `json:"user_id"`
	ClientID   *string `json:"client_id"`
	ClientName *string `json:"client_name"`
	Role       *string `json:"role"`
	MayAct     bool    `json:"may_act"`
}

type clientStore struct {
	db    database.DBProvider
	users *store.UsersStore
}

func newClientStore(db database.DBProvider, users *store.UsersStore) *clientStore {
	return &clientStore{db: db, users: users}
}

func (s *clientStore) List(ctx context.Context) ([]listedClient, error) {
	q := s.db.DB(ctx).Queries
	clients, err := listMSPClients(ctx, q, nil)
	if err != nil {
		return nil, err
	}
	out := make([]listedClient, len(clients))
	at := make(map[string]int, len(clients))
	for i, c := range clients {
		out[i].client, at[c.ID] = c, i
	}
	if len(clients) == 0 {
		return out, nil
	}
	counts, err := q.CountFleetHostsPerClient(ctx, math.MaxInt64)
	if err != nil {
		return nil, err
	}
	for _, n := range counts {
		if i, ok := at[n.ID]; ok {
			c := &out[i]
			c.HostCount, c.Active30d, c.Outdated, c.Security = int(n.Hosts), n.Active30d, n.Outdated, n.Security
		}
	}
	return out, nil
}

func listMSPClients(ctx context.Context, q *db.Queries, onlyID *string) ([]client, error) {
	rows, err := q.ListMSPClients(ctx, onlyID)
	if err != nil {
		return nil, err
	}
	groups, err := q.ListMSPClientGroups(ctx, onlyID)
	if err != nil {
		return nil, err
	}
	byClient := map[string][]hostGroup{}
	for _, g := range groups {
		byClient[g.ClientID] = append(byClient[g.ClientID], hostGroup{ID: g.ID, Name: g.Name})
	}
	out := make([]client, 0, len(rows))
	for _, r := range rows {
		c := client{ID: r.ID, Name: r.Name, HostGroups: byClient[r.ID], HostCount: int(r.HostCount), ConflictCount: int(r.ConflictCount), UserCount: int(r.UserCount), ActOutsideWindow: r.ActOutsideWindow}
		if c.HostGroups == nil {
			c.HostGroups = []hostGroup{}
		}
		out = append(out, c)
	}
	return out, nil
}

func oneMSPClient(ctx context.Context, q *db.Queries, id string) (*client, error) {
	l, err := listMSPClients(ctx, q, &id)
	if err != nil {
		return nil, err
	}
	if len(l) != 1 {
		return nil, errClientGone
	}
	return &l[0], nil
}

func (s *clientStore) Conflicts(ctx context.Context) ([]conflict, error) {
	rows, err := s.db.DB(ctx).Queries.ListMSPGroupConflicts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]conflict, 0, len(rows))
	for _, r := range rows {
		out = append(out, conflict{HostID: r.ID, FriendlyName: r.FriendlyName, Clients: r.Clients})
	}
	return out, nil
}

func (s *clientStore) Users(ctx context.Context) ([]listedUser, error) {
	rows, err := s.db.DB(ctx).Queries.ListMSPClientUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]listedUser, 0, len(rows))
	for _, r := range rows {
		out = append(out, listedUser(r))
	}
	return out, nil
}

func (s *clientStore) User(ctx context.Context, userID string) (*clientUser, error) {
	return mspClientUser(ctx, s.db.DB(ctx).Queries, userID)
}

func mspClientUser(ctx context.Context, q *db.Queries, userID string) (*clientUser, error) {
	r, err := q.GetMSPClientUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u := clientUser(r)
	return &u, nil
}

func (s *clientStore) Create(ctx context.Context, name string, groupIDs []string, outsideWindow *bool, caller store.CallerExpect, audit store.AuditEntry) (*client, error) {
	id := uuid.NewString()
	return s.write(ctx, caller, audit, func(q *db.Queries, mayManagePolicies bool) (*client, map[string]any, error) {
		if outsideWindow != nil && *outsideWindow && !mayManagePolicies {
			return nil, nil, errNeedsPolicies
		}
		if err := q.CreateMSPClient(ctx, db.CreateMSPClientParams{ID: id, Name: name, ActOutsideWindow: outsideWindow}); err != nil {
			return nil, nil, err
		}
		if err := mapHostGroups(ctx, q, id, groupIDs); err != nil {
			return nil, nil, err
		}
		c, err := oneMSPClient(ctx, q, id)
		return c, map[string]any{}, err
	})
}

func (s *clientStore) Update(ctx context.Context, id, name string, groupIDs []string, outsideWindow *bool, caller store.CallerExpect, audit store.AuditEntry) (*client, error) {
	return s.write(ctx, caller, audit, func(q *db.Queries, mayManagePolicies bool) (*client, map[string]any, error) {
		before, err := lockMSPClient(ctx, q, id)
		if err != nil {
			return nil, nil, err
		}
		if outsideWindow != nil && *outsideWindow != before.ActOutsideWindow && !mayManagePolicies {
			return nil, nil, errNeedsPolicies
		}
		if err := q.UpdateMSPClient(ctx, db.UpdateMSPClientParams{ID: id, Name: name, ActOutsideWindow: outsideWindow}); err != nil {
			return nil, nil, err
		}
		if err := mapHostGroups(ctx, q, id, groupIDs); err != nil {
			return nil, nil, err
		}
		c, err := oneMSPClient(ctx, q, id)
		return c, map[string]any{"previous_name": before.Name, "previous_host_groups": before.HostGroups, "previous_act_outside_window": before.ActOutsideWindow}, err
	})
}

// Delete removes a client without users. Its host groups stay and lose their client.
func (s *clientStore) Delete(ctx context.Context, id string, caller store.CallerExpect, audit store.AuditEntry) error {
	_, err := s.write(ctx, caller, audit, func(q *db.Queries, mayManagePolicies bool) (*client, map[string]any, error) {
		before, err := lockMSPClient(ctx, q, id)
		if err != nil {
			return nil, nil, err
		}
		return before, map[string]any{}, q.DeleteMSPClient(ctx, id)
	})
	return err
}

func (s *clientStore) write(ctx context.Context, caller store.CallerExpect, audit store.AuditEntry, change func(q *db.Queries, mayManagePolicies bool) (*client, map[string]any, error)) (*client, error) {
	var out *client
	// A superadmin is never asked about single permissions.
	mayManagePolicies := caller.Role == "superadmin"
	if own := caller.StillAuthorised; own != nil {
		caller.StillAuthorised = func(c store.RoleCheck) bool {
			mayManagePolicies = c.Caller != nil && c.Caller.CanManagePolicies
			return own(c)
		}
	}
	err := s.users.AdminTx(ctx, caller, func(tx *store.AdminTx) error {
		if err := tx.CheckCaller(ctx); err != nil {
			return err
		}
		c, meta, err := change(tx.Q, mayManagePolicies)
		if err != nil {
			return err
		}
		out = c
		meta["client_id"], meta["client_name"], meta["host_groups"], meta["act_outside_window"] = c.ID, c.Name, c.HostGroups, c.ActOutsideWindow
		audit.Metadata = meta
		return tx.Audit(ctx, audit)
	})
	if err != nil {
		return nil, mspWriteError(err)
	}
	return out, nil
}

func lockMSPClient(ctx context.Context, q *db.Queries, id string) (*client, error) {
	if _, err := q.GetMSPClientForUpdate(ctx, id); err != nil {
		return nil, mspClientGone(err)
	}
	return oneMSPClient(ctx, q, id)
}

func mspClientGone(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errClientGone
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
		return &hostGroupsTakenError{IDs: taken}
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
		return errClientNameTaken
	case "msp_client_groups_host_group_id_fkey":
		return errHostGroupGone
	case "msp_client_users_client_id_fkey":
		return errClientHasUsers
	}
	return err
}
