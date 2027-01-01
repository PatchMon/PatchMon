package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrEnrolmentDailyLimit means the enrolment token has created as many hosts today as it may.
var ErrEnrolmentDailyLimit = errors.New("the enrolment token's daily host limit is reached")

// ErrEnrolmentTokenUnusable means the enrolment token was deleted, switched off or expired before the host was created.
var ErrEnrolmentTokenUnusable = errors.New("the enrolment token can no longer be used")

// HostsStore provides host access via sqlc.
type HostsStore struct {
	db    database.DBProvider
	seats SeatPolicy
}

// SeatPolicy prepares, outside any transaction, the check that admits or refuses a new host under the seat lock.
type SeatPolicy interface {
	SeatCheck(ctx context.Context, h *models.Host) (func(context.Context, SeatTx) error, error)
	HostsChanged(ctx context.Context)
}

// WithSeatPolicy makes every Create run the policy under the seat lock.
func (s *HostsStore) WithSeatPolicy(p SeatPolicy) *HostsStore {
	s.seats = p
	return s
}

// NewHostsStore creates a new hosts store.
func NewHostsStore(db database.DBProvider) *HostsStore {
	return &HostsStore{db: db}
}

// List returns all hosts, or those in ids, with only the fields ListHosts reads.
func (s *HostsStore) List(ctx context.Context, ids ...string) ([]models.Host, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListHosts(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]models.Host, len(rows))
	for i, h := range rows {
		out[i] = listedHost(h)
	}
	return out, nil
}

func listedHost(h db.ListHostsRow) models.Host {
	return models.Host{
		ID: h.ID, FriendlyName: h.FriendlyName, Hostname: h.Hostname, IP: h.Ip, OSType: h.OsType, OSVersion: h.OsVersion, Architecture: h.Architecture,
		Status: h.Status, LastUpdate: pgTime(h.LastUpdate), AgentVersion: h.AgentVersion, DockerEnabled: h.DockerEnabled, NeedsReboot: h.NeedsReboot,
		ApiID: h.ApiID, HostDownAlertsEnabled: h.HostDownAlertsEnabled, ReadOnlyAt: pgTimePtr(h.ReadOnlyAt),
	}
}

// ListPaginated returns hosts with pagination.
func (s *HostsStore) ListPaginated(ctx context.Context, limit, offset int) ([]models.Host, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListHostsPaginated(ctx, db.ListHostsPaginatedParams{
		Limit:  safeconv.ClampToInt32(limit),
		Offset: safeconv.ClampToInt32(offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]models.Host, len(rows))
	for i, r := range rows {
		out[i] = models.Host{
			ID:                r.ID,
			FriendlyName:      r.FriendlyName,
			Hostname:          r.Hostname,
			IP:                r.Ip,
			OSType:            r.OsType,
			OSVersion:         r.OsVersion,
			Architecture:      r.Architecture,
			LastUpdate:        pgTime(r.LastUpdate),
			Status:            r.Status,
			ApiID:             r.ApiID,
			AgentVersion:      r.AgentVersion,
			AutoUpdate:        r.AutoUpdate,
			CreatedAt:         pgTime(r.CreatedAt),
			Notes:             r.Notes,
			SystemUptime:      r.SystemUptime,
			BootTime:          pgtime.PtrTz(r.BootTime),
			NeedsReboot:       r.NeedsReboot,
			DockerEnabled:     r.DockerEnabled,
			ComplianceEnabled: r.ComplianceEnabled,
		}
	}
	return out, nil
}

// HostOption is a lightweight host reference for filters and selectors.
type HostOption struct {
	ID             string  `json:"id"`
	FriendlyName   string  `json:"friendly_name"`
	Hostname       *string `json:"hostname"`
	OSType         string  `json:"os_type"`
	Status         string  `json:"status"`
	PackageManager *string `json:"package_manager"`
}

// ListOptions returns lightweight host records without package counts or groups.
func (s *HostsStore) ListOptions(ctx context.Context, search string, limit, offset int) ([]HostOption, error) {
	d := s.db.DB(ctx)
	if limit <= 0 {
		limit = 100
	}
	if limit > 5000 {
		limit = 5000
	}
	if offset < 0 {
		offset = 0
	}
	arg := db.ListHostOptionsParams{
		RowLimit:  safeconv.ClampToInt32(limit),
		RowOffset: safeconv.ClampToInt32(offset),
	}
	if search != "" {
		arg.Search = &search
	}
	rows, err := d.Queries.ListHostOptions(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]HostOption, len(rows))
	for i, r := range rows {
		out[i] = HostOption{
			ID:             r.ID,
			FriendlyName:   r.FriendlyName,
			Hostname:       r.Hostname,
			OSType:         r.OsType,
			Status:         r.Status,
			PackageManager: r.PackageManager,
		}
	}
	return out, nil
}

// Count returns total host count.
func (s *HostsStore) Count(ctx context.Context) (int, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.CountHosts(ctx)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// GetWithInventory returns a host with its disks, interfaces, DNS servers and installation events, which can take megabytes. The other
// lookups leave them empty.
func (s *HostsStore) GetWithInventory(ctx context.Context, id string) (*models.Host, error) {
	rows, err := s.db.DB(ctx).Queries.GetHostsByIDs(ctx, []string{id})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return dbHostToModel(rows[0]), nil
}

// AnyInterfaceAddress reports whether match holds for an address of the host's interfaces. It keeps one address at a time.
func (s *HostsStore) AnyInterfaceAddress(ctx context.Context, id string, match func(string) bool) (bool, error) {
	rows, err := s.db.DB(ctx).Raw(ctx, `SELECT a->>'address' FROM hosts h,
		jsonb_array_elements(CASE WHEN jsonb_typeof(h.network_interfaces) = 'array' THEN h.network_interfaces ELSE '[]' END) i,
		jsonb_array_elements(CASE WHEN jsonb_typeof(i->'addresses') = 'array' THEN i->'addresses' ELSE '[]' END) a
		WHERE h.id = $1 AND jsonb_typeof(a->'address') = 'string'`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return false, err
		}
		if match(address) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// TopByUpdates returns the hosts with the most pending updates, of hostIDs only when it is not nil.
func (s *HostsStore) TopByUpdates(ctx context.Context, hostIDs []string, limit int) ([]db.TopHostsByUpdatesRow, error) {
	return s.db.DB(ctx).Queries.TopHostsByUpdates(ctx, db.TopHostsByUpdatesParams{HostIds: hostIDs, RowLimit: safeconv.ClampToInt32(limit)})
}

// ReadSize returns how much GetWithInventory and the host page read for a host, all 0 when there is no such host.
func (s *HostsStore) ReadSize(ctx context.Context, id string) (db.GetHostReadSizeRow, error) {
	size, err := s.db.DB(ctx).Queries.GetHostReadSize(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return size, nil
	}
	return size, err
}

// GetByID returns a host by ID.
func (s *HostsStore) GetByID(ctx context.Context, id string) (*models.Host, error) {
	hosts, err := s.GetByIDs(ctx, []string{id})
	if err != nil || len(hosts) == 0 {
		return nil, err
	}
	return &hosts[0], nil
}

// GetByIDs returns hosts by IDs in one query. Preserves input order.
func (s *HostsStore) GetByIDs(ctx context.Context, ids []string) ([]models.Host, error) {
	d := s.db.DB(ctx)
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := d.Queries.GetCompactHostsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]models.Host)
	for _, h := range rows {
		byID[h.ID] = *dbHostToModel(db.Host(h))
	}
	ordered := make([]models.Host, 0, len(ids))
	for _, id := range ids {
		if h, ok := byID[id]; ok {
			ordered = append(ordered, h)
		}
	}
	return ordered, nil
}

// GetByApiID returns a host by api_id.
func (s *HostsStore) GetByApiID(ctx context.Context, apiID string) (*models.Host, error) {
	d := s.db.DB(ctx)
	h, err := d.Queries.GetCompactHostByApiID(ctx, apiID)
	if err != nil {
		return nil, err
	}
	return dbHostToModel(db.Host(h)), nil
}

// GetByMachineIDAndName returns the oldest host whose enrolment or reported
// machine ID matches machineID after normalisation, with a case-insensitive
// friendly_name, or nil when none exists or machineID is not a usable ID.
func (s *HostsStore) GetByMachineIDAndName(ctx context.Context, machineID, friendlyName string) (*models.Host, error) {
	norm := util.NormaliseMachineID(machineID)
	if norm == "" {
		return nil, nil
	}
	d := s.db.DB(ctx)
	id, err := d.Queries.GetHostIDByMachineIDAndName(ctx, db.GetHostIDByMachineIDAndNameParams{NormalisedMachineID: norm, FriendlyName: friendlyName})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.GetByID(ctx, id)
}

// ListExistingApiIDs returns requested api_ids that exist in this database context.
func (s *HostsStore) ListExistingApiIDs(ctx context.Context, apiIDs []string) (map[string]struct{}, error) {
	if len(apiIDs) == 0 {
		return map[string]struct{}{}, nil
	}
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListExistingHostApiIDs(ctx, apiIDs)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]struct{}, len(rows))
	for _, id := range rows {
		allowed[id] = struct{}{}
	}
	return allowed, nil
}

// Create creates a new host.
func (s *HostsStore) Create(ctx context.Context, h *models.Host) error {
	return s.CreateWithGroups(ctx, h, nil, nil)
}

// CreateWithGroups creates the host and its group memberships in one transaction, which also counts a host with an
// enrolment token against that token's daily limit (ErrEnrolmentDailyLimit) and needs the token to be usable (ErrEnrolmentTokenUnusable). With a check it runs
// the policy write check around the memberships, so a refused group leaves no host behind.
func (s *HostsStore) CreateWithGroups(ctx context.Context, h *models.Host, groupIDs []string, check PolicyWriteCheck) error {
	d := s.db.DB(ctx)
	if h.ID == "" {
		h.ID = uuid.New().String()
	}
	now := time.Now()
	h.CreatedAt = now
	h.UpdatedAt = now
	h.LastUpdate = now
	pgNow := pgtime.From(now)
	params := db.CreateHostParams{
		ID:                     h.ID,
		MachineID:              h.MachineID,
		FriendlyName:           h.FriendlyName,
		Ip:                     h.IP,
		OsType:                 h.OSType,
		OsVersion:              h.OSVersion,
		Architecture:           h.Architecture,
		LastUpdate:             pgNow,
		Status:                 h.Status,
		ApiID:                  h.ApiID,
		ApiKey:                 h.ApiKey,
		AgentVersion:           h.AgentVersion,
		AutoUpdate:             h.AutoUpdate,
		CreatedAt:              pgNow,
		UpdatedAt:              pgNow,
		DockerEnabled:          h.DockerEnabled,
		ComplianceEnabled:      h.ComplianceEnabled,
		ComplianceOnDemandOnly: h.ComplianceOnDemandOnly,
		ExpectedPlatform:       h.ExpectedPlatform,
		EnrolmentTokenID:       h.EnrolmentTokenID,
		EnrolmentMachineID:     h.EnrolmentMachineID,
	}
	if s.seats == nil && len(groupIDs) == 0 && h.EnrolmentTokenID == nil {
		return d.Queries.CreateHost(ctx, params)
	}
	var seatCheck func(context.Context, SeatTx) error
	if s.seats != nil {
		c, err := s.seats.SeatCheck(ctx, h)
		if err != nil {
			return err
		}
		seatCheck = c
	}
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if check != nil && len(groupIDs) > 0 {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('policies_write'))"); err != nil {
			return err
		}
	}
	if h.EnrolmentTokenID != nil {
		n, err := q.ReserveAutoEnrollmentHost(ctx, *h.EnrolmentTokenID)
		if err != nil {
			return err
		}
		if n == 0 {
			usable, err := q.AutoEnrollmentTokenUsable(ctx, *h.EnrolmentTokenID)
			if err != nil {
				return err
			}
			if !usable {
				return ErrEnrolmentTokenUnusable
			}
			return ErrEnrolmentDailyLimit
		}
	}
	if seatCheck != nil {
		if err := q.LicenseSeatLock(ctx); err != nil {
			return err
		}
		if err := seatCheck(ctx, SeatTx{q: q}); err != nil {
			return err
		}
	}
	if err := q.CreateHost(ctx, params); err != nil {
		return err
	}
	if len(groupIDs) > 0 {
		if h.EnrolmentTokenID != nil {
			if _, err := tx.Exec(ctx, `SELECT set_config('patchmon.enrolment_token_id', $1, true)`, *h.EnrolmentTokenID); err != nil {
				return err
			}
		}
		if check != nil {
			if err := check.Before(ctx, q); err != nil {
				return err
			}
		}
		for _, gid := range groupIDs {
			if err := q.InsertHostGroupMembership(ctx, db.InsertHostGroupMembershipParams{ID: uuid.New().String(), HostID: h.ID, HostGroupID: gid}); err != nil {
				return err
			}
		}
		if check != nil {
			if err := check.After(ctx, q); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.seats != nil {
		s.seats.HostsChanged(ctx)
	}
	return nil
}

// ReissueApiKey replaces the API key of a host that no agent has ever reported
// for and that was not re-issued in the last 60 seconds. It returns false when
// the row no longer qualifies, so a report racing the re-issue always wins.
func (s *HostsStore) ReissueApiKey(ctx context.Context, id, apiKeyHash string) (bool, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.ReissueHostApiKey(ctx, db.ReissueHostApiKeyParams{ID: id, ApiKey: apiKeyHash})
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// IdentityFingerprintUpdate is the new clone-detection state for a host.
type IdentityFingerprintUpdate struct {
	Fingerprint     string
	PrevFingerprint *string
	ChangedAt       time.Time
	ConflictAt      *time.Time
}

// UpdateIdentityFingerprint stores the host's machine fingerprint state. An
// existing identity_conflict_at is kept.
func (s *HostsStore) UpdateIdentityFingerprint(ctx context.Context, id string, u IdentityFingerprintUpdate) error {
	d := s.db.DB(ctx)
	fp := u.Fingerprint
	return d.Queries.UpdateHostIdentityFingerprint(ctx, db.UpdateHostIdentityFingerprintParams{
		Fingerprint:     &fp,
		PrevFingerprint: u.PrevFingerprint,
		ChangedAt:       pgtime.From(u.ChangedAt),
		ConflictAt:      pgtime.FromPtr(u.ConflictAt),
		ID:              id,
	})
}

// DismissIdentityConflict clears the possible-clone flag and the fingerprint
// history, so one more change is not read as a flap. It returns false when no
// host has that ID.
func (s *HostsStore) DismissIdentityConflict(ctx context.Context, id string) (bool, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.DismissHostIdentityConflict(ctx, id)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// UpdateFriendlyName updates a host's friendly name.
func (s *HostsStore) UpdateFriendlyName(ctx context.Context, id, friendlyName string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostFriendlyName(ctx, db.UpdateHostFriendlyNameParams{
		FriendlyName: friendlyName,
		ID:           id,
	})
}

// UpdateNotes updates a host's notes.
func (s *HostsStore) UpdateNotes(ctx context.Context, id string, notes *string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostNotes(ctx, db.UpdateHostNotesParams{
		Notes: notes,
		ID:    id,
	})
}

// UpdateConnection updates a host's ip and hostname.
func (s *HostsStore) UpdateConnection(ctx context.Context, id string, ip, hostname *string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostConnection(ctx, db.UpdateHostConnectionParams{
		Ip:       ip,
		Hostname: hostname,
		ID:       id,
	})
}

// SetPrimaryInterface sets the primary (main) network interface for a host.
// Pass nil or empty string to clear. Does not update hosts.ip; caller should derive and call UpdateConnection if needed.
func (s *HostsStore) SetPrimaryInterface(ctx context.Context, id string, interfaceName *string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostPrimaryInterface(ctx, db.UpdateHostPrimaryInterfaceParams{
		PrimaryInterface: interfaceName,
		ID:               id,
	})
}

// UpdateAutoUpdate updates a host's auto_update setting.
func (s *HostsStore) UpdateAutoUpdate(ctx context.Context, id string, autoUpdate bool) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostAutoUpdate(ctx, db.UpdateHostAutoUpdateParams{
		AutoUpdate: autoUpdate,
		ID:         id,
	})
}

// UpdateHostDownAlerts updates a host's host_down_alerts_enabled setting.
func (s *HostsStore) UpdateHostDownAlerts(ctx context.Context, id string, enabled *bool) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostDownAlerts(ctx, db.UpdateHostDownAlertsParams{
		HostDownAlertsEnabled: enabled,
		ID:                    id,
	})
}

// UpdateDockerEnabled updates a host's docker_enabled setting. When the
// operator transitions docker from disabled → enabled, docker_hash is also
// cleared so the next agent ping is forced to ship a full docker payload.
// Disabling, or re-flagging an already-enabled host, leaves the existing
// hash alone.
func (s *HostsStore) UpdateDockerEnabled(ctx context.Context, id string, enabled bool) error {
	d := s.db.DB(ctx)
	return d.Queries.ClearHostDockerHashOnEnable(ctx, db.ClearHostDockerHashOnEnableParams{
		DockerEnabled: enabled,
		ID:            id,
	})
}

// UpdateComplianceEnabled updates a host's compliance_enabled setting. Clears
// compliance_hash on disabled→enabled transitions for the same reason as
// UpdateDockerEnabled — see that comment.
func (s *HostsStore) UpdateComplianceEnabled(ctx context.Context, id string, enabled bool) error {
	d := s.db.DB(ctx)
	return d.Queries.ClearHostComplianceHashOnEnable(ctx, db.ClearHostComplianceHashOnEnableParams{
		ComplianceEnabled: enabled,
		ID:                id,
	})
}

// UpdateComplianceMode updates compliance_enabled and compliance_on_demand_only.
func (s *HostsStore) UpdateComplianceMode(ctx context.Context, id string, complianceEnabled, complianceOnDemandOnly bool) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostComplianceMode(ctx, db.UpdateHostComplianceModeParams{
		ComplianceEnabled:      complianceEnabled,
		ComplianceOnDemandOnly: complianceOnDemandOnly,
		ID:                     id,
	})
}

// UpdateComplianceScanners updates openscap and docker bench scanner toggles.
func (s *HostsStore) UpdateComplianceScanners(ctx context.Context, id string, openscapEnabled, dockerBenchEnabled bool) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostComplianceScanners(ctx, db.UpdateHostComplianceScannersParams{
		ComplianceOpenscapEnabled:    openscapEnabled,
		ComplianceDockerBenchEnabled: dockerBenchEnabled,
		ID:                           id,
	})
}

// UpdateComplianceDefaultProfile saves the default compliance scan profile for a host.
func (s *HostsStore) UpdateComplianceDefaultProfile(ctx context.Context, id string, profileID *string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostComplianceDefaultProfile(ctx, db.UpdateHostComplianceDefaultProfileParams{
		ComplianceDefaultProfileID: profileID,
		ID:                         id,
	})
}

// UpdateComplianceScannerStatus updates the persisted compliance scanner status from agent.
func (s *HostsStore) UpdateComplianceScannerStatus(ctx context.Context, id string, statusJSON []byte, updatedAt time.Time) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostComplianceScannerStatus(ctx, db.UpdateHostComplianceScannerStatusParams{
		ComplianceScannerStatus:    statusJSON,
		ComplianceScannerUpdatedAt: pgtime.From(updatedAt),
		ID:                         id,
	})
}

// PatchRunInProgressMessage is returned when an agent update is refused because the host is patching.
const PatchRunInProgressMessage = "A patch run is in progress on this host. Try again when it finishes."

// Why a host's agent must not restart now.
const (
	AgentBusyPatching  = "patch_run"
	AgentBusyRebooting = "reboot"
)

// AgentBusy is why the host's agent must not restart now, or empty: a restart ends a patch run and, on agents
// before 2.2.0, the countdown of a reboot.
func (s *HostsStore) AgentBusy(ctx context.Context, hostID string) (string, error) {
	q := s.db.DB(ctx).Queries
	if hold, err := runHold(ctx, q, hostID); err != nil || hold != nil {
		return AgentBusyPatching, err
	}
	if rebooting, err := q.HostRebootUnderWay(ctx, hostID); err != nil || rebooting {
		return AgentBusyRebooting, err
	}
	return "", nil
}

// HasActivePatchRun reports whether the host has a queued, validating or running patch run.
func (s *HostsStore) HasActivePatchRun(ctx context.Context, hostID string) (bool, error) {
	d := s.db.DB(ctx)
	return d.Queries.HostHasActivePatchRun(ctx, hostID)
}

// SetPatchRebootPending flags the host as needing a restart until its boot time changes.
func (s *HostsStore) SetPatchRebootPending(ctx context.Context, hostID, reason string) error {
	d := s.db.DB(ctx)
	return d.Queries.SetHostPatchRebootPending(ctx, db.SetHostPatchRebootPendingParams{ID: hostID, RebootReason: &reason})
}

// SetAwaitingPostPatchReport marks a host as awaiting a fresh inventory report after a real patch run completed.
func (s *HostsStore) SetAwaitingPostPatchReport(ctx context.Context, hostID string, patchRunID *string) error {
	d := s.db.DB(ctx)
	return d.Queries.SetHostAwaitingPostPatchReport(ctx, db.SetHostAwaitingPostPatchReportParams{
		AwaitingPostPatchReportRunID: patchRunID,
		ID:                           hostID,
	})
}

// RestoreAwaitingPostPatchReport marks the host as awaiting runID's post-patch report unless it already awaits one or runID no longer waits for a verdict.
func (s *HostsStore) RestoreAwaitingPostPatchReport(ctx context.Context, hostID, runID string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.RestoreHostAwaitingPostPatchReport(ctx, db.RestoreHostAwaitingPostPatchReportParams{HostID: hostID, RunID: &runID})
	return n > 0, err
}

// UpdateApiCredentials updates api_id and api_key for a host.
func (s *HostsStore) UpdateApiCredentials(ctx context.Context, id, apiID, apiKeyHash string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostApiCredentials(ctx, db.UpdateHostApiCredentialsParams{
		ApiID:  apiID,
		ApiKey: apiKeyHash,
		ID:     id,
	})
}

// UpdatePing updates last_update and status to active for a host (agent ping).
func (s *HostsStore) UpdatePing(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostPing(ctx, id)
}

// HostHashes is the per-section hash snapshot for one host. Pointers
// distinguish "no stored hash yet" (nil — agent must send full content) from
// "stored hash present and known".
type HostHashes struct {
	PackagesHash   *string
	ReposHash      *string
	InterfacesHash *string
	HostnameHash   *string
	DockerHash     *string
	ComplianceHash *string
}

// HostCheckin is the minimal host snapshot loaded on the per-ping hot path.
// Combines auth verification (api_key), display fields (friendlyName,
// hostname), integration toggles, and the six per-section hashes into one
// SELECT.
type HostCheckin struct {
	ID                string
	ApiKey            string
	FriendlyName      string
	Hostname          *string
	DockerEnabled     bool
	ComplianceEnabled bool
	Hashes            HostHashes
	ReportedHostID    *string
	Identity          IdentityFingerprintState
	Seat              models.Host
	AgentPermissions  []byte
}

// IdentityFingerprintState is the stored clone-detection state for a host.
type IdentityFingerprintState struct {
	Fingerprint     *string
	PrevFingerprint *string
	ChangedAt       *time.Time
	ConflictAt      *time.Time
}

// GetCheckin returns the host snapshot used by ServePing's hash compare.
// One SELECT against hosts indexed by api_id (unique).
func (s *HostsStore) GetCheckin(ctx context.Context, apiID string) (*HostCheckin, error) {
	d := s.db.DB(ctx)
	row, err := d.Queries.GetHostCheckin(ctx, apiID)
	if err != nil {
		return nil, err
	}
	return &HostCheckin{
		ID:                row.ID,
		ApiKey:            row.ApiKey,
		FriendlyName:      row.FriendlyName,
		Hostname:          row.Hostname,
		DockerEnabled:     row.DockerEnabled,
		ComplianceEnabled: row.ComplianceEnabled,
		Hashes: HostHashes{
			PackagesHash:   row.PackagesHash,
			ReposHash:      row.ReposHash,
			InterfacesHash: row.InterfacesHash,
			HostnameHash:   row.HostnameHash,
			DockerHash:     row.DockerHash,
			ComplianceHash: row.ComplianceHash,
		},
		ReportedHostID:   row.ReportedHostID,
		AgentPermissions: row.AgentPermissions,
		Identity: IdentityFingerprintState{
			Fingerprint:     row.IdentityFingerprint,
			PrevFingerprint: row.IdentityPrevFingerprint,
			ChangedAt:       pgTimePtr(row.IdentityFingerprintChangedAt),
			ConflictAt:      pgTimePtr(row.IdentityConflictAt),
		},
		Seat: models.Host{
			ID:                     row.ID,
			ApiID:                  apiID,
			Status:                 row.Status,
			CreatedAt:              row.CreatedAt.Time,
			LastUpdate:             row.LastUpdate.Time,
			MachineID:              row.MachineID,
			OSType:                 row.OsType,
			PackageManager:         row.PackageManager,
			ExpectedPlatform:       row.ExpectedPlatform,
			LicenseRefusedPlatform: row.LicenseRefusedPlatform,
			ReadOnlyAt:             pgTimePtr(row.ReadOnlyAt),
			ReadOnlyReleasedAt:     pgTimePtr(row.ReadOnlyReleasedAt),
		},
	}, nil
}

// HostMetricsParams are the volatile metrics the agent ships every check-in.
// Pointer fields preserve "agent did not collect" semantics; pre-marshalled
// JSON for disk_details / load_average matches the existing UpdateHostFromReport
// convention.
type HostMetricsParams struct {
	CPUCores     *int32
	CPUModel     *string
	RAMInstalled *float64
	SwapSize     *float64
	DiskDetails  []byte
	SystemUptime *string
	// BootTime, when non-nil, is the host's boot instant (UTC). Written to
	// hosts.boot_time via the COALESCE-guarded UpdateHostMetrics so a ping
	// that omits it leaves the column untouched.
	BootTime     *time.Time
	LoadAverage  []byte
	NeedsReboot  *bool
	RebootReason *string
	AgentVersion *string
	// ConfigVersion and ReportedHostID must already be validated.
	ConfigVersion  *string
	ReportedHostID *string
	// AgentPermissions is the agent's reported host policy, already normalised; nil leaves it unchanged.
	AgentPermissions []byte
}

// UpdateMetrics writes ping-side volatile metrics. Every column is guarded so a
// ping that omits a metric leaves the stored value alone.
func (s *HostsStore) UpdateMetrics(ctx context.Context, id string, m HostMetricsParams) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdateHostMetrics(ctx, db.UpdateHostMetricsParams{
		CpuCores:         m.CPUCores,
		CpuModel:         cutCopy(m.CPUModel, maxShortText),
		RamInstalled:     m.RAMInstalled,
		SwapSize:         m.SwapSize,
		DiskDetails:      m.DiskDetails,
		SystemUptime:     cutCopy(m.SystemUptime, maxShortText),
		BootTime:         pgtime.FromPtrTz(m.BootTime),
		LoadAverage:      m.LoadAverage,
		NeedsReboot:      m.NeedsReboot,
		RebootReason:     cutCopy(m.RebootReason, maxLineText),
		AgentVersion:     cutCopy(m.AgentVersion, maxShortText),
		ConfigVersion:    m.ConfigVersion,
		ReportedHostID:   m.ReportedHostID,
		AgentPermissions: m.AgentPermissions,
		ID:               id,
	})
}

// SetAgentPermissions stores the host policy an agent reported on a full report.
func (s *HostsStore) SetAgentPermissions(ctx context.Context, id string, perms []byte) error {
	return s.db.DB(ctx).Queries.SetHostAgentPermissions(ctx, db.SetHostAgentPermissionsParams{ID: id, AgentPermissions: perms})
}

// SetInstallWarning stores the agent's install-integrity warning; nil leaves it unchanged.
func (s *HostsStore) SetInstallWarning(ctx context.Context, id string, warning *string) error {
	w := normaliseInstallWarning(warning)
	if w == nil {
		return nil
	}
	return s.db.DB(ctx).Queries.SetHostInstallWarning(ctx, db.SetHostInstallWarningParams{ID: id, InstallWarning: *w})
}

// UpdateDockerHash sets docker_hash on the host. Called from the docker
// ingestion handler after agent docker data has been written. Empty hash
// (NULL semantics) is permitted — the next ping will then force a full
// docker payload.
func (s *HostsStore) UpdateDockerHash(ctx context.Context, id, hash string) error {
	d := s.db.DB(ctx)
	var arg *string
	if hash != "" {
		arg = &hash
	}
	return d.Queries.UpdateHostDockerHash(ctx, db.UpdateHostDockerHashParams{
		DockerHash: arg,
		ID:         id,
	})
}

// UpdateComplianceHash sets compliance_hash on the host. Called from the
// compliance ingestion handler after a scan has been persisted.
func (s *HostsStore) UpdateComplianceHash(ctx context.Context, id, hash string) error {
	d := s.db.DB(ctx)
	var arg *string
	if hash != "" {
		arg = &hash
	}
	return d.Queries.UpdateHostComplianceHash(ctx, db.UpdateHostComplianceHashParams{
		ComplianceHash: arg,
		ID:             id,
	})
}

// Delete deletes a host.
func (s *HostsStore) Delete(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	if err := d.Queries.DeleteHost(ctx, id); err != nil {
		return err
	}
	matchAfterHostDelete(ctx, d)
	if s.seats != nil {
		s.seats.HostsChanged(ctx)
	}
	return nil
}

// DeleteMany deletes multiple hosts.
func (s *HostsStore) DeleteMany(ctx context.Context, ids []string) (int64, error) {
	d := s.db.DB(ctx)
	if len(ids) == 0 {
		return 0, nil
	}
	if err := d.Queries.DeleteHostsByIDs(ctx, ids); err != nil {
		return 0, err
	}
	matchAfterHostDelete(ctx, d)
	if s.seats != nil {
		s.seats.HostsChanged(ctx)
	}
	return int64(len(ids)), nil
}

// GetHostGroups returns host groups for a host.
func (s *HostsStore) GetHostGroups(ctx context.Context, hostID string) ([]models.HostGroup, error) {
	groups, err := s.GetHostGroupsForHosts(ctx, []string{hostID})
	if err != nil {
		return nil, err
	}
	return groups[hostID], nil
}

// GetHostGroupsForHosts returns host groups for multiple hosts in one query.
func (s *HostsStore) GetHostGroupsForHosts(ctx context.Context, hostIDs []string) (map[string][]models.HostGroup, error) {
	d := s.db.DB(ctx)
	out := make(map[string][]models.HostGroup)
	if len(hostIDs) == 0 {
		return out, nil
	}
	for _, id := range hostIDs {
		out[id] = nil
	}
	rows, err := d.Queries.GetHostGroupsForHosts(ctx, hostIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.HostID] = append(out[r.HostID], dbHostGroupToModel(r))
	}
	return out, nil
}

// SetHostGroupsChecked replaces the group memberships of every host in one transaction, with the
// policy write check run before and after.
func (s *HostsStore) SetHostGroupsChecked(ctx context.Context, hostIDs, groupIDs []string, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		for _, hid := range hostIDs {
			if err := q.DeleteHostGroupMembershipsExcept(ctx, db.DeleteHostGroupMembershipsExceptParams{HostID: hid, KeepGroupIds: emptyIfNil(groupIDs)}); err != nil {
				return err
			}
			for _, gid := range groupIDs {
				if err := q.InsertHostGroupMembership(ctx, db.InsertHostGroupMembershipParams{ID: uuid.New().String(), HostID: hid, HostGroupID: gid}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ErrOutsideHostGroups means a host is in none of the host groups that a credential is limited to.
var ErrOutsideHostGroups = errors.New("the host is outside the credential's host groups")

// HostEdit is what an edit changes. Nil fields stay as they are.
type HostEdit struct {
	FriendlyName *string
	SetNotes     bool
	Notes        *string
	GroupIDs     *[]string
	// Within limits the edit to a host in one of these groups, and to its memberships of them. Nil means no limit.
	Within []string
}

// lockHost locks a host and then its memberships of within, in the order in which deleting a host takes them. With within it first
// takes the policies_write lock, as every change of memberships does. It returns
// pgx.ErrNoRows for a host that is gone, and ErrOutsideHostGroups for one in none of the groups.
func lockHost(ctx context.Context, q *db.Queries, hostID string, within []string) error {
	if within != nil {
		if err := q.LockPolicyWrites(ctx); err != nil {
			return err
		}
	}
	if _, err := q.LockHostRow(ctx, hostID); err != nil || within == nil {
		return err
	}
	in, err := q.LockHostGroupMembershipsWithin(ctx, db.LockHostGroupMembershipsWithinParams{HostID: hostID, GroupIds: within})
	if err == nil && len(in) == 0 {
		err = ErrOutsideHostGroups
	}
	return err
}

// EditHost makes all changes of e or none, with the policy write check run before and after a change of the groups.
func (s *HostsStore) EditHost(ctx context.Context, hostID string, e HostEdit, check PolicyWriteCheck) error {
	if e.GroupIDs == nil {
		check = nil
	}
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		if err := lockHost(ctx, q, hostID, e.Within); err != nil {
			return err
		}
		if e.GroupIDs != nil {
			var err error
			if e.Within != nil {
				err = q.DeleteHostGroupMembershipsWithin(ctx, db.DeleteHostGroupMembershipsWithinParams{HostID: hostID, WithinGroupIds: e.Within, KeepGroupIds: emptyIfNil(*e.GroupIDs)})
			} else {
				err = q.DeleteHostGroupMembershipsExcept(ctx, db.DeleteHostGroupMembershipsExceptParams{HostID: hostID, KeepGroupIds: emptyIfNil(*e.GroupIDs)})
			}
			if err != nil {
				return err
			}
			for _, gid := range *e.GroupIDs {
				if err := q.InsertHostGroupMembership(ctx, db.InsertHostGroupMembershipParams{ID: uuid.New().String(), HostID: hostID, HostGroupID: gid}); err != nil {
					return err
				}
			}
		}
		if e.FriendlyName != nil {
			if err := q.UpdateHostFriendlyName(ctx, db.UpdateHostFriendlyNameParams{FriendlyName: *e.FriendlyName, ID: hostID}); err != nil {
				return err
			}
		}
		if e.SetNotes {
			return q.UpdateHostNotes(ctx, db.UpdateHostNotesParams{Notes: e.Notes, ID: hostID})
		}
		return nil
	})
}

// DeleteWithin deletes a host that is in one of the groups of within, or any host when it is nil.
func (s *HostsStore) DeleteWithin(ctx context.Context, id string, within []string) error {
	if within == nil {
		return s.Delete(ctx, id)
	}
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := lockHost(ctx, q, id, within); err != nil {
		return err
	}
	if err := q.DeleteHost(ctx, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	matchAfterHostDelete(ctx, d)
	if s.seats != nil {
		s.seats.HostsChanged(ctx)
	}
	return nil
}

// AddHostGroupsChecked adds every host to the groups in one transaction and keeps its other
// memberships, with the policy write check run before and after.
func (s *HostsStore) AddHostGroupsChecked(ctx context.Context, hostIDs, groupIDs []string, check PolicyWriteCheck) error {
	return policyWrite(ctx, s.db.DB(ctx), check, func(_ pgx.Tx, q *db.Queries) error {
		for _, hid := range hostIDs {
			for _, gid := range groupIDs {
				if err := q.InsertHostGroupMembership(ctx, db.InsertHostGroupMembershipParams{ID: uuid.New().String(), HostID: hid, HostGroupID: gid}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// HostPackageStats holds package counts for a host (for scoped API include=stats).
type HostPackageStats struct {
	Total    int
	Outdated int
	Security int
}

// ListForScopedApi returns hosts optionally filtered by group IDs, with host groups and optional package stats.
// If groupIDs is empty, all hosts are returned. Unless it is nil, within keeps the hosts to those in one of its groups. If includeStats is true, statsMap is populated per host ID.
func (s *HostsStore) ListForScopedApi(ctx context.Context, groupIDs, within []string, includeStats bool) (hosts []models.Host, groupsMap map[string][]models.HostGroup, statsMap map[string]HostPackageStats, err error) {
	d := s.db.DB(ctx)
	var hostIDs []string
	if len(groupIDs) == 0 {
		groupIDs = within
	}
	if within == nil && len(groupIDs) == 0 {
		all, err := s.List(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		hosts = all
		for _, h := range all {
			hostIDs = append(hostIDs, h.ID)
		}
	} else {
		hostIDs, err = d.Queries.GetHostIDsInGroups(ctx, db.GetHostIDsInGroupsParams{GroupIds: groupIDs, Within: within})
		if err != nil {
			return nil, nil, nil, err
		}
		if len(hostIDs) == 0 {
			return []models.Host{}, make(map[string][]models.HostGroup), nil, nil
		}
		hosts, err = s.List(ctx, hostIDs...)
		if err != nil {
			return nil, nil, nil, err
		}
		place := make(map[string]int, len(hostIDs))
		for i, id := range hostIDs {
			place[id] = i
		}
		slices.SortFunc(hosts, func(a, b models.Host) int { return place[a.ID] - place[b.ID] })
	}

	groupsMap, err = s.GetHostGroupsForHosts(ctx, hostIDs)
	if err != nil {
		return nil, nil, nil, err
	}

	if includeStats && len(hostIDs) > 0 {
		rows, err := d.Queries.GetHostPackageStatsByHostIDs(ctx, hostIDs)
		if err != nil {
			return nil, nil, nil, err
		}
		statsMap = make(map[string]HostPackageStats)
		for _, r := range rows {
			statsMap[r.HostID] = HostPackageStats{
				Total:    int(r.Total),
				Outdated: int(r.Outdated),
				Security: int(r.Security),
			}
		}
	}

	return hosts, groupsMap, statsMap, nil
}

// SetLicenseRefused records the platform a host's report declared when the licence refused it; empty clears it.
func (s *HostsStore) SetLicenseRefused(ctx context.Context, id, platform string) error {
	d := s.db.DB(ctx)
	if platform == "" {
		return d.Queries.ClearHostLicenseRefused(ctx, id)
	}
	return d.Queries.SetHostLicenseRefused(ctx, db.SetHostLicenseRefusedParams{ID: id, LicenseRefusedPlatform: &platform})
}

// Reasons a host's agent report was refused for its size.
const (
	ReportRejectedBodyTooLarge    = "report_body_too_large"
	ReportRejectedTooManyPackages = "report_too_many_packages"
	ReportRejectedTooManyEntries  = "report_too_many_entries"
	ReportRejectedTextTooLong     = "report_text_too_long"
)

// MarkReportRejected flags a refused report, keeping the first refusal time; true means newly flagged.
func (s *HostsStore) MarkReportRejected(ctx context.Context, id, reason, message string, at time.Time) (bool, error) {
	d := s.db.DB(ctx)
	return d.Queries.MarkHostReportRejected(ctx, db.MarkHostReportRejectedParams{
		HostID:     id,
		Reason:     reason,
		Message:    message,
		RejectedAt: pgtime.From(at),
	})
}

// PackageStats returns the host's installed, outdated and security update counts.
func (s *HostsStore) PackageStats(ctx context.Context, hostID string) (HostPackageStats, error) {
	rows, err := s.db.DB(ctx).Queries.GetHostPackageStatsByHostIDs(ctx, []string{hostID})
	if err != nil {
		return HostPackageStats{}, err
	}
	for _, r := range rows {
		if r.HostID == hostID {
			return HostPackageStats{Total: int(r.Total), Outdated: int(r.Outdated), Security: int(r.Security)}, nil
		}
	}
	return HostPackageStats{}, nil
}
