package msp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
)

type actionRoute struct {
	name, permission string
	// run or host names the path parameter; without both the host is host_id in the body.
	run, host string
}

// clientActions are the routes with which a client user changes something.
var clientActions = map[route]actionRoute{
	{http.MethodPost, "/api/v1/patching/trigger"}:           {name: "patch", permission: "can_manage_patching"},
	{http.MethodPost, "/api/v1/patching/runs/{id}/approve"}: {name: "approve", permission: "can_manage_patching", run: "id"},
	{http.MethodPost, "/api/v1/patching/runs/{id}/decline"}: {name: "decline", permission: "can_manage_patching", run: "id"},
	{http.MethodPost, "/api/v1/patching/runs/{id}/retry"}:   {name: "retry", permission: "can_manage_patching", run: "id"},
	{http.MethodPost, "/api/v1/patching/runs/{id}/stop"}:    {name: "stop", permission: "can_manage_patching", run: "id"},
	{http.MethodPost, "/api/v1/hosts/{hostId}/reboot"}:      {name: "reboot", permission: "can_reboot_hosts", host: "hostId"},
}

const (
	auditClientAction = "msp_client_action"
	accessEnded       = "The client user who asked for this no longer has access to the host"

	// rightsSQL has a row only for an active user of client $2 who may act.
	rightsSQL = `SELECT concat_ws(' ', m.role, p.can_manage_patching, p.can_reboot_hosts, c.act_outside_window), p.can_manage_patching, p.can_reboot_hosts, c.act_outside_window
		FROM public.users u JOIN public.msp_client_users m ON m.user_id = u.id JOIN public.role_permissions p ON p.role = m.role JOIN public.msp_clients c ON c.id = m.client_id
		WHERE u.id = $1 AND u.is_active AND u.role = 'patchmon_msp_client' AND m.client_id = $2 AND m.may_act`
)

// hostOfClient is ownHost for the client in a query's parameter instead of the connection's setting.
func hostOfClient(column, client string) string {
	return strings.ReplaceAll(on(ownHost, column), currentClient, client+"::text")
}

type rights struct {
	all                    string
	patch, reboot, outside bool
}

func (r rights) has(permission string) bool {
	switch permission {
	case "can_manage_patching":
		return r.patch
	case "can_reboot_hosts":
		return r.reboot
	}
	return false
}

func readRights(ctx context.Context, query clientscope.QueryRow, userID, clientID string) (r rights, err error) {
	err = query(ctx, rightsSQL, userID, clientID).Scan(&r.all, &r.patch, &r.reboot, &r.outside)
	if errors.Is(err, pgx.ErrNoRows) {
		return rights{}, nil
	}
	return r, err
}

// maxActionBody is far above any real patch request, and below what the server makes other requests wait for.
const maxActionBody = 64 << 10

// bodyHostID leaves the body for the handler, which refuses one it cannot read. small is false for a body over maxActionBody.
func bodyHostID(r *http.Request) (hostID string, small bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxActionBody+1))
	r.Body = io.NopCloser(bytes.NewReader(raw))
	if len(raw) > maxActionBody {
		return "", false
	}
	var body struct {
		HostID string `json:"host_id"`
	}
	if err != nil || handler.DecodeJSON(r, &body) != nil {
		body.HostID = ""
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	return body.HostID, true
}

func (h *scopeHook) Act(ctx context.Context, client, normal clientscope.QueryRow, r clientscope.ActionRequest) (clientscope.Verdict, error) {
	var v clientscope.Verdict
	s, ok := clientscope.From(ctx)
	act, known := clientActions[route{r.Method, r.Pattern}]
	if !ok || !known {
		return v, nil
	}
	may, err := readRights(ctx, normal, s.UserID, s.ClientID)
	if err != nil || !may.has(act.permission) {
		return v, err
	}
	a := clientscope.Action{Name: act.name, Rights: may.all, IP: r.IP, UserAgent: r.UserAgent()}
	if act.run != "" {
		a.RunID = r.Param(act.run)
		err := client(ctx, `SELECT host_id FROM patch_runs WHERE id = $1`, a.RunID).Scan(&a.HostID)
		if errors.Is(err, pgx.ErrNoRows) {
			return v, nil
		}
		if err != nil {
			return v, err
		}
		own, err := clientscope.OwnRuns(ctx, normal, s.ClientID, a.RunID)
		if err != nil {
			return v, err
		}
		if len(own) == 0 {
			v.Refusal = &clientscope.Refusal{Code: "not_your_run", Message: "Your provider started this run, so only they can change it"}
			return v, nil
		}
		v.Action = &a
		return v, nil
	}
	if act.host != "" {
		a.HostID = r.Param(act.host)
	} else {
		var small bool
		if a.HostID, small = bodyHostID(r.Request); !small {
			v.Refusal = &clientscope.Refusal{Code: "request_too_large", Message: "The request is too large"}
			return v, nil
		}
	}
	var visible bool
	if err := client(ctx, `SELECT EXISTS (SELECT 1 FROM hosts WHERE id = $1)`, a.HostID).Scan(&visible); err != nil {
		return v, err
	}
	if visible {
		v.Action = &a
	}
	return v, nil
}

func (h *scopeHook) StillMay(ctx context.Context, tx pgx.Tx, s clientscope.Scope, a clientscope.Action) (bool, error) {
	// Mapping, role and user changes hold the first lock, host group changes the second.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared(7262616101), pg_advisory_xact_lock_shared(hashtext('policies_write'))`); err != nil {
		return false, err
	}
	now, err := readRights(ctx, tx.QueryRow, s.UserID, s.ClientID)
	if err != nil || now.all == "" || now.all != a.Rights || now.outside != s.OutsideWindow {
		return false, err
	}
	var own bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.hosts t WHERE t.id = $1 AND `+hostOfClient("t.id", "$2")+`)`, a.HostID, s.ClientID).Scan(&own); err != nil || !own {
		return false, err
	}
	details, err := json.Marshal(map[string]string{"action": a.Name, "client_id": s.ClientID, "host_id": a.HostID, "patch_run_id": a.RunID})
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO public.audit_logs (id, event, user_id, ip_address, user_agent, details, success) VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF(LEFT($5, 512), ''), $6, true)`,
		uuid.NewString(), auditClientAction, s.UserID, a.IP, strings.ToValidUTF8(strings.ReplaceAll(a.UserAgent, "\x00", ""), ""), string(details))
	return err == nil, err
}

func (h *scopeHook) stillAllowed(ctx context.Context, query clientscope.QueryRow, userID, clientID, hostID string, patch, reboot bool) (string, error) {
	if !h.Licensed(ctx) {
		return "Client logins are not licensed at the moment", nil
	}
	now, err := readRights(ctx, query, userID, clientID)
	if err != nil {
		return "", err
	}
	if patch && !now.patch || reboot && !now.reboot {
		return accessEnded, nil
	}
	var own bool
	if err := query(ctx, `SELECT EXISTS (SELECT 1 FROM public.hosts t WHERE t.id = $1 AND `+hostOfClient("t.id", "$2")+`)`, hostID, clientID).Scan(&own); err != nil {
		return "", err
	}
	if !own {
		return accessEnded, nil
	}
	return "", nil
}

func (h *scopeHook) RunRefusal(ctx context.Context, query clientscope.QueryRow, runID string) (string, error) {
	var clientID, hostID, userID string
	var reboots bool
	// A client user who approved the run answers for it. After a staff approval the requester still needs access,
	// but the reboot was the staff's choice.
	err := query(ctx, `SELECT COALESCE(r.policy_snapshot->>'client_id', ''), r.host_id, COALESCE(a.id, r.triggered_by_user_id, r.requested_by_user_id_snapshot, ''),
			r.reboot_policy <> 'never' AND (a.id IS NOT NULL OR r.approved_by_user_id IS NULL)
		FROM public.patch_runs r LEFT JOIN public.users a ON a.id = r.approved_by_user_id AND a.role = 'patchmon_msp_client' WHERE r.id = $1`, runID).
		Scan(&clientID, &hostID, &userID, &reboots)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && clientID == "" {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return h.stillAllowed(ctx, query, userID, clientID, hostID, true, reboots)
}

func (h *scopeHook) RebootRefusal(ctx context.Context, query clientscope.QueryRow, rebootID string) (string, error) {
	var runID string
	if err := query(ctx, `SELECT COALESCE((SELECT patch_run_id FROM public.host_reboots WHERE id = $1 AND source = 'patch_run'), '')`, rebootID).Scan(&runID); err != nil {
		return "", err
	}
	if runID != "" {
		return h.RunRefusal(ctx, query, runID)
	}
	var userID, hostID, clientID string
	err := query(ctx, `SELECT u.id, r.host_id, COALESCE(m.client_id, '') FROM public.host_reboots r JOIN public.users u ON u.id = r.requested_by_user_id
		LEFT JOIN public.msp_client_users m ON m.user_id = u.id WHERE r.id = $1 AND r.source = 'manual' AND u.role = 'patchmon_msp_client'`, rebootID).Scan(&userID, &hostID, &clientID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return h.stillAllowed(ctx, query, userID, clientID, hostID, false, true)
}

func (h *scopeHook) HeldToWindow(ctx context.Context, query clientscope.QueryRow, runID, rebootID string) (hostID string, err error) {
	// A run that staff approved is theirs, a check changes nothing, and the reboot after a run follows the run.
	err = query(ctx, `SELECT COALESCE(
		(SELECT r.host_id FROM public.patch_runs r JOIN public.msp_clients c ON c.id = r.policy_snapshot->>'client_id'
			WHERE r.id = $1 AND NOT r.dry_run AND NOT c.act_outside_window
				AND (r.approved_by_user_id IS NULL OR EXISTS (SELECT 1 FROM public.msp_client_users a WHERE a.user_id = r.approved_by_user_id))),
		(SELECT b.host_id FROM public.host_reboots b JOIN public.msp_client_users m ON m.user_id = b.requested_by_user_id JOIN public.msp_clients c ON c.id = m.client_id
			WHERE b.id = $2 AND b.source = 'manual' AND NOT c.act_outside_window), '')`, runID, rebootID).Scan(&hostID)
	return hostID, err
}
