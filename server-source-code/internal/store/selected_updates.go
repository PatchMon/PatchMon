package store

import "context"

// SelectedUpdate describes the reported package state used by an explicit patch preview.
type SelectedUpdate struct {
	Name        string  `json:"name"`
	Installed   string  `json:"installed_version"`
	Available   *string `json:"available_version"`
	NeedsUpdate bool    `json:"needs_update"`
}

func (s *PatchRunsStore) SelectedUpdates(ctx context.Context, hostID string, names []string) ([]SelectedUpdate, error) {
	rows, err := s.db.DB(ctx).Raw(ctx, `SELECT p.name,hp.current_version,hp.available_version,hp.needs_update FROM host_packages hp JOIN packages p ON p.id=hp.package_id WHERE hp.host_id=$1 AND p.name=ANY($2::text[]) ORDER BY p.name`, hostID, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SelectedUpdate{}
	for rows.Next() {
		var item SelectedUpdate
		if err := rows.Scan(&item.Name, &item.Installed, &item.Available, &item.NeedsUpdate); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
