package store

import (
	"context"
	"reflect"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// SettingsChange edits the locked settings row, and stops the save by returning an error. perms reads inside the same transaction:
// using another connection here could exhaust the pool while others wait for the row.
type SettingsChange func(perms *PermissionsStore, s *models.Settings) error

type txDB struct{ q *db.Queries }

func (t txDB) DB(context.Context) *database.DB { return &database.DB{Queries: t.q} }

func changeLocked(ctx context.Context, q *db.Queries, change SettingsChange) (before, after models.Settings, err error) {
	row, err := q.GetFirstSettingsForUpdate(ctx)
	if err != nil {
		return before, after, err
	}
	before = dbSettingToModel(row)
	after = before
	return before, after, change(NewPermissionsStore(txDB{q}), &after)
}

// Edit applies change to the current settings and saves everything but the OIDC columns, which need EditOidc.
func (s *SettingsStore) Edit(ctx context.Context, change SettingsChange) (*models.Settings, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	before, after, err := changeLocked(ctx, q, change)
	if err != nil {
		return nil, err
	}
	if err := q.UpdateSettings(ctx, settingsToUpdateParams(&after)); err != nil {
		return nil, err
	}
	if discord := settingsToDiscordParams(&after); !reflect.DeepEqual(discord, settingsToDiscordParams(&before)) {
		if err := q.UpdateDiscordSettings(ctx, discord); err != nil {
			return nil, err
		}
	}
	return &after, tx.Commit(ctx)
}

// EditOidc does the same for the OIDC columns only, and refuses a change that leaves no superadmin a way in (ErrLastWayIn).
func (s *SettingsStore) EditOidc(ctx context.Context, change SettingsChange) (*models.Settings, error) {
	var after models.Settings
	err := adminTx(ctx, s.db, func(q *db.Queries) error {
		var err error
		if _, after, err = changeLocked(ctx, q, change); err != nil {
			return err
		}
		if err := q.UpdateOidcSettings(ctx, settingsToOidcParams(&after)); err != nil {
			return err
		}
		return superadminCanSignIn(ctx, q, s.signInPolicy, wayInChange{})
	})
	return &after, err
}
