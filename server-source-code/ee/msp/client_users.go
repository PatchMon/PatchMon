package msp

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func createClientUser(ctx context.Context, users *store.UsersStore, u *models.User, clientID, role string, maxUsers *int, caller store.CallerExpect, audit store.AuditEntry) (*clientUser, error) {
	u.Role = models.RoleMSPClient
	var out *clientUser
	err := users.AdminTx(ctx, func(tx *store.AdminTx) error {
		if err := tx.CheckGrant(ctx, caller, "", role); err != nil {
			return err
		}
		if maxUsers != nil {
			n, err := tx.Q.CountUsers(ctx)
			if err != nil {
				return err
			}
			if n >= int64(*maxUsers) {
				return errUserLimit
			}
		}
		if _, err := tx.Q.GetMSPClientForShare(ctx, clientID); err != nil {
			return mspClientGone(err)
		}
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		var err error
		out, err = saveClientUser(ctx, tx, u.ID, clientID, role, audit, map[string]any{"username": u.Username})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func saveClientUser(ctx context.Context, tx *store.AdminTx, userID, clientID, role string, audit store.AuditEntry, meta map[string]any) (*clientUser, error) {
	if err := tx.Q.SaveMSPClientUser(ctx, db.SaveMSPClientUserParams{UserID: userID, ClientID: clientID, Role: role}); err != nil {
		return nil, err
	}
	out, err := mspClientUser(ctx, tx.Q, userID)
	if err != nil {
		return nil, err
	}
	meta["client_id"], meta["client_name"], meta["role"] = out.ClientID, out.ClientName, out.Role
	audit.TargetUserID, audit.Metadata = userID, meta
	return out, tx.Audit(ctx, audit)
}

// setClientUser gives a user a client and the role they hold there. A staff user, told apart by act.Expect.Role,
// loses their sessions, trusted devices, calendar feeds, MCP grants and account link in the same transaction.
func setClientUser(ctx context.Context, users *store.UsersStore, userID string, act store.AdminAct, clientID, role string, audit store.AuditEntry) (*clientUser, error) {
	wasStaff := act.Expect.Role != models.RoleMSPClient
	revoke := store.AccessRevocation{Sessions: wasStaff, TrustedDevices: wasStaff, AccountLink: wasStaff, By: &act,
		MCP: store.MCPAuditEntry{ActorID: act.Caller.ID, Detail: "role_changed", IP: act.Caller.IP}}
	var out *clientUser
	err := users.ChangeRevoking(ctx, userID, revoke, func(tx *store.AdminTx) error {
		if err := tx.CheckGrant(ctx, act.Caller, act.Expect.Role, role); err != nil {
			return err
		}
		if _, err := tx.Q.GetMSPClientForShare(ctx, clientID); err != nil {
			return mspClientGone(err)
		}
		meta := map[string]any{}
		if wasStaff {
			meta["previous_role"] = act.Expect.Role
			tokens, err := tx.Q.ListActiveTokensCreatedByUser(ctx, &userID)
			if err != nil {
				return err
			}
			if len(tokens) > 0 {
				return errOwnsAPITokens
			}
			if err := tx.SetRole(ctx, userID, act.Caller.ID, models.RoleMSPClient); err != nil {
				return err
			}
		} else {
			before, err := mspClientUser(ctx, tx.Q, userID)
			if err != nil {
				return err
			}
			if before != nil {
				meta["previous_client_id"], meta["previous_client_name"], meta["previous_role"] = before.ClientID, before.ClientName, before.Role
			}
		}
		var err error
		out, err = saveClientUser(ctx, tx, userID, clientID, role, audit, meta)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// releaseClientUser turns a client user into a staff user with role and ends their sessions.
func releaseClientUser(ctx context.Context, users *store.UsersStore, userID string, act store.AdminAct, role string, audit store.AuditEntry) error {
	if act.Expect.Role != models.RoleMSPClient || role == models.RoleMSPClient {
		return store.ErrReservedRole
	}
	revoke := store.AccessRevocation{Sessions: true, By: &act, MCP: store.MCPAuditEntry{ActorID: act.Caller.ID, Detail: "role_changed", IP: act.Caller.IP}}
	return users.ChangeRevoking(ctx, userID, revoke, func(tx *store.AdminTx) error {
		if err := tx.CheckGrant(ctx, act.Caller, act.Expect.Role, role); err != nil {
			return err
		}
		meta := map[string]any{"role": role}
		before, err := mspClientUser(ctx, tx.Q, userID)
		if err != nil {
			return err
		}
		if before != nil {
			meta["client_id"], meta["client_name"], meta["previous_role"] = before.ClientID, before.ClientName, before.Role
		}
		if err := tx.Q.DeleteMSPClientUser(ctx, userID); err != nil {
			return err
		}
		if err := tx.SetRole(ctx, userID, act.Caller.ID, role); err != nil {
			return err
		}
		audit.TargetUserID, audit.Metadata = userID, meta
		return tx.Audit(ctx, audit)
	})
}
