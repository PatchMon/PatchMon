package store

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// MCPPatchRequestsStore provides MCP selected-update preview and submission intents via sqlc.
type MCPPatchRequestsStore struct {
	db database.DBProvider
}

// NewMCPPatchRequestsStore creates a new MCP patch requests store.
func NewMCPPatchRequestsStore(db database.DBProvider) *MCPPatchRequestsStore {
	return &MCPPatchRequestsStore{db: db}
}

// MCPPatchRequestOwner identifies the user, client and grant that own an intent.
type MCPPatchRequestOwner struct {
	UserID   string
	ClientID string
	GrantID  string
}

// MCPPatchRequest is a new preview intent.
type MCPPatchRequest struct {
	ID           string
	Owner        MCPPatchRequestOwner
	HostID       string
	PackageNames []byte
	Snapshot     []byte
	RunID        string
}

// MCPPatchClaim is a preview claimed for submission.
type MCPPatchClaim struct {
	HostID       string
	RunID        string
	PackageNames []byte
	Snapshot     []byte
}

// MCPPatchRequestState is the recorded state of an intent.
type MCPPatchRequestState struct {
	State     string
	RunID     string
	Result    []byte
	UpdatedAt time.Time
}

// MCPPatchRequestEvent is one intent in the activity log.
type MCPPatchRequestEvent struct {
	CreatedAt time.Time
	UserID    string
	ClientID  string
	HostID    string
	Packages  string
	State     string
	RunStatus string
	RunID     string
}

// Create stores a preview intent and returns its expiry.
func (s *MCPPatchRequestsStore) Create(ctx context.Context, r MCPPatchRequest) (time.Time, error) {
	t, err := s.db.DB(ctx).Queries.InsertMCPPatchRequest(ctx, db.InsertMCPPatchRequestParams{
		ID: r.ID, UserID: r.Owner.UserID, ClientID: r.Owner.ClientID, GrantID: r.Owner.GrantID,
		HostID: r.HostID, PackageNames: r.PackageNames, Snapshot: r.Snapshot, RunID: r.RunID,
	})
	return t.Time, err
}

// Claim atomically moves an owned, unexpired preview to submitting.
func (s *MCPPatchRequestsStore) Claim(ctx context.Context, id string, o MCPPatchRequestOwner) (MCPPatchClaim, error) {
	r, err := s.db.DB(ctx).Queries.ClaimMCPPatchRequest(ctx, db.ClaimMCPPatchRequestParams{ID: id, UserID: o.UserID, ClientID: o.ClientID, GrantID: o.GrantID})
	return MCPPatchClaim{HostID: r.HostID, RunID: r.RunID, PackageNames: r.PackageNames, Snapshot: r.Snapshot}, err
}

// State returns the recorded state of an owned intent.
func (s *MCPPatchRequestsStore) State(ctx context.Context, id string, o MCPPatchRequestOwner) (MCPPatchRequestState, error) {
	r, err := s.db.DB(ctx).Queries.GetMCPPatchRequestState(ctx, db.GetMCPPatchRequestStateParams{ID: id, UserID: o.UserID, ClientID: o.ClientID, GrantID: o.GrantID})
	return MCPPatchRequestState{State: r.State, RunID: r.RunID, Result: r.Result, UpdatedAt: r.UpdatedAt.Time}, err
}

// Finish records the outcome of a submitting intent.
func (s *MCPPatchRequestsStore) Finish(ctx context.Context, id, state string, result []byte) error {
	return s.db.DB(ctx).Queries.FinishMCPPatchRequest(ctx, db.FinishMCPPatchRequestParams{ID: id, State: state, Result: result})
}

// Recent lists the 200 newest intents with their run status.
func (s *MCPPatchRequestsStore) Recent(ctx context.Context) ([]MCPPatchRequestEvent, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPPatchRequestActivity(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MCPPatchRequestEvent, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPPatchRequestEvent{CreatedAt: r.CreatedAt.Time, UserID: r.UserID, ClientID: r.ClientID, HostID: r.HostID, Packages: r.PackageNames, State: r.State, RunStatus: r.RunStatus, RunID: r.RunID})
	}
	return out, nil
}
