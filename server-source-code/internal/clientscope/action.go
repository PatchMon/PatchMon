package clientscope

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// ErrAccessChanged means a client user's rights changed between the check of a request and its work.
var ErrAccessChanged = errors.New("client access changed")

// ActionRequest is a request to a ClientAction route. Act may read the body and must put it back.
type ActionRequest struct {
	*http.Request
	Pattern string
	Param   func(name string) string
	IP      string
}

// Verdict is Act's decision. Without Action and Refusal the request runs on the client's own connection, where it finds
// nothing that is not the client's and can change nothing.
type Verdict struct {
	Action  *Action
	Refusal *Refusal
}

// Refusal is a 403 about something the client can see.
type Refusal struct{ Code, Message string }

// Action is the one thing a request may change, as it was allowed.
type Action struct {
	Name, HostID, RunID string
	// Rights is compared again before the work: a role that changed meanwhile ends the action.
	Rights        string
	IP, UserAgent string
}

type actionKey struct{}

type normalKey struct{}

func WithAction(ctx context.Context, a Action) context.Context {
	return context.WithValue(ctx, actionKey{}, a)
}

// WithNormal keeps the normal database for details about something the client's connection has already shown.
func WithNormal(ctx context.Context, d *database.DB) context.Context {
	return context.WithValue(ctx, normalKey{}, d)
}

// Normal returns the normal database of a client user's request, or nil.
func Normal(ctx context.Context) *database.DB {
	d, _ := ctx.Value(normalKey{}).(*database.DB)
	return d
}

// Begin starts the transaction that does a request's work. A client user's request gets one only for the action it was
// allowed, and only while it still is.
func Begin(ctx context.Context, begin func(context.Context) (pgx.Tx, error)) (pgx.Tx, error) {
	s, client := From(ctx)
	if !client {
		return begin(ctx)
	}
	a, ok := ctx.Value(actionKey{}).(Action)
	if !ok || installed == nil || !installed.Licensed(ctx) {
		return nil, ErrAccessChanged
	}
	tx, err := begin(ctx)
	if err != nil {
		return nil, err
	}
	may, err := installed.StillMay(ctx, tx, s, a)
	if err == nil && !may {
		err = ErrAccessChanged
	}
	if err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return nil, err
	}
	return tx, nil
}

// OwnRuns returns which of the runs a user of the client asked for, also when that user was moved or deleted since.
func OwnRuns(ctx context.Context, query QueryRow, clientID string, ids ...string) (own []string, err error) {
	err = query(ctx, `SELECT COALESCE(array_agg(id), '{}') FROM public.patch_runs WHERE id = ANY($1) AND policy_snapshot->>'client_id' = $2`, ids, clientID).Scan(&own)
	return own, err
}
