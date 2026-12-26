package msp

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func createClientUser(ctx context.Context, users *store.UsersStore, u *models.User, clientID, role string, mayAct *bool, maxUsers *int, caller store.CallerExpect, audit store.AuditEntry) (*clientUser, error) {
	u.Role = models.RoleMSPClient
	if own := caller.StillAuthorised; mayAct != nil && *mayAct {
		caller.StillAuthorised = func(c store.RoleCheck) bool {
			return c.Caller != nil && store.CoversClientUsers(c.Caller) && (own == nil || own(c))
		}
	}
	var out *clientUser
	err := users.AdminTx(ctx, caller, func(tx *store.AdminTx) error {
		if err := tx.CheckGrant(ctx, role); err != nil {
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
		out, err = saveClientUser(ctx, tx, u.ID, clientID, role, mayAct, audit, map[string]any{"username": u.Username})
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func saveClientUser(ctx context.Context, tx *store.AdminTx, userID, clientID, role string, mayAct *bool, audit store.AuditEntry, meta map[string]any) (*clientUser, error) {
	if err := tx.Q.SaveMSPClientUser(ctx, db.SaveMSPClientUserParams{UserID: userID, ClientID: clientID, Role: role, MayAct: mayAct}); err != nil {
		return nil, err
	}
	out, err := mspClientUser(ctx, tx.Q, userID)
	if err != nil {
		return nil, err
	}
	meta["client_id"], meta["client_name"], meta["role"], meta["may_act"] = out.ClientID, out.ClientName, out.Role, out.MayAct
	audit.TargetUserID, audit.Metadata = userID, meta
	return out, tx.Audit(ctx, audit)
}

// setClientUser gives a user a client and the role they hold there. A staff user, told apart by act.Expect.Role,
// loses their sessions, trusted devices, calendar feeds, MCP grants and account link in the same transaction.
func setClientUser(ctx context.Context, users *store.UsersStore, userID string, act store.AdminAct, clientID, role string, mayAct *bool, audit store.AuditEntry) (*clientUser, error) {
	wasStaff := act.Expect.Role != models.RoleMSPClient
	revoke := store.AccessRevocation{AccountLink: wasStaff, By: &act,
		MCP: store.MCPAuditEntry{ActorID: act.Caller.ID, Detail: "role_changed", IP: act.Caller.IP}}
	var out *clientUser
	err := users.ChangeRevoking(ctx, userID, revoke, func(tx *store.AdminTx) error {
		if err := tx.CheckGrant(ctx, role); err != nil {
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
			if err := tx.SetRole(ctx, models.RoleMSPClient); err != nil {
				return err
			}
		} else {
			before, err := mspClientUser(ctx, tx.Q, userID)
			if err != nil {
				return err
			}
			if before != nil {
				meta["previous_client_id"], meta["previous_client_name"], meta["previous_role"], meta["previous_may_act"] = before.ClientID, before.ClientName, before.Role, before.MayAct
			}
		}
		var err error
		out, err = saveClientUser(ctx, tx, userID, clientID, role, mayAct, audit, meta)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// releaseClientUser turns a client user, or an account without a client, into a staff user with role and ends their sessions and trusted devices.
func releaseClientUser(ctx context.Context, users *store.UsersStore, userID string, act store.AdminAct, role string, audit store.AuditEntry) error {
	if act.Expect.Role != models.RoleMSPClient || role == models.RoleMSPClient {
		return store.ErrReservedRole
	}
	revoke := store.AccessRevocation{By: &act, MCP: store.MCPAuditEntry{ActorID: act.Caller.ID, Detail: "role_changed", IP: act.Caller.IP}}
	return users.ChangeRevoking(ctx, userID, revoke, func(tx *store.AdminTx) error {
		if err := tx.CheckGrant(ctx, role); err != nil {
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
		if err := tx.EndClientReboots(ctx); err != nil {
			return err
		}
		if err := tx.Q.DeleteMSPClientUser(ctx, userID); err != nil {
			return err
		}
		if err := tx.SetRole(ctx, role); err != nil {
			return err
		}
		audit.TargetUserID, audit.Metadata = userID, meta
		return tx.Audit(ctx, audit)
	})
}
