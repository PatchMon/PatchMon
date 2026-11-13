package store

import (
	"context"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// SelectedUpdate describes the reported package state used by an explicit patch preview.
type SelectedUpdate struct {
	Name        string  `json:"name"`
	Installed   string  `json:"installed_version"`
	Available   *string `json:"available_version"`
	NeedsUpdate bool    `json:"needs_update"`
}

func (s *PatchRunsStore) SelectedUpdates(ctx context.Context, hostID string, names []string) ([]SelectedUpdate, error) {
	rows, err := s.db.DB(ctx).Queries.ListSelectedHostUpdates(ctx, db.ListSelectedHostUpdatesParams{HostID: hostID, Names: names})
	if err != nil {
		return nil, err
	}
	out := []SelectedUpdate{}
	for _, r := range rows {
		out = append(out, SelectedUpdate{Name: r.Name, Installed: r.CurrentVersion, Available: r.AvailableVersion, NeedsUpdate: r.NeedsUpdate})
	}
	return out, nil
}
