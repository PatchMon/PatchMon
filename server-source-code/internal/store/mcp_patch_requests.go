package store

import (
	"context"
	"errors"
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

// RecordBeforeRun stores what is known about a submitting intent before its run exists.
func (s *MCPPatchRequestsStore) RecordBeforeRun(ctx context.Context, id string, known []byte) error {
	n, err := s.db.DB(ctx).Queries.RecordMCPPatchRequestBeforeRun(ctx, db.RecordMCPPatchRequestBeforeRunParams{ID: id, Result: known})
	if err == nil && n == 0 {
		return errors.New("the request is no longer being submitted")
	}
	return err
}

// Finish records the outcome of a submitting intent. The submit's own outcome replaces one that a retry worked out from the run.
func (s *MCPPatchRequestsStore) Finish(ctx context.Context, id, state string, result []byte) error {
	return s.db.DB(ctx).Queries.FinishMCPPatchRequest(ctx, db.FinishMCPPatchRequestParams{ID: id, State: state, Result: result})
}
