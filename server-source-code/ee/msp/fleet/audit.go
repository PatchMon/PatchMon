package fleet

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/google/uuid"
)

const (
	auditClientCreated   = "fleet_client_created"
	auditClientRemoved   = "fleet_client_removed"
	auditClientRenamed   = "fleet_client_renamed"
	auditCodeCreated     = "fleet_code_created"
	auditCodeCancelled   = "fleet_code_cancelled"
	auditMemberJoined    = "fleet_member_joined"
	auditMemberConfirmed = "fleet_member_confirmed"
	auditMemberPaused    = "fleet_member_paused"
	auditMemberResumed   = "fleet_member_resumed"
	auditMemberEnded     = "fleet_member_ended"

	auditLicenceRequested  = "fleet_licence_requested"
	auditLicenceIssued     = "fleet_licence_issued"
	auditLicenceWaiting    = "fleet_licence_waiting"
	auditLicenceEnded      = "fleet_licence_ended"
	auditLicenceHandedOver = "fleet_licence_handed_over"

	auditFleetJoined     = "fleet_joined"
	auditFleetJoinFailed = "fleet_join_failed"
	auditFleetLeft       = "fleet_left"
	auditFleetRemoved    = "fleet_removed_by_home"
	auditFleetShares     = "fleet_client_totals_changed"
)

type who struct {
	userID    string
	ip        string
	userAgent string
	requestID string
}

func whoIs(r *http.Request) who {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	requestID, _ := r.Context().Value(middleware.RequestIDKey).(string)
	ip := clientip.FromRequest(r)
	if ip == "" {
		ip = r.RemoteAddr
	}
	return who{userID: userID, ip: cleanText(ip, 64), userAgent: cleanText(r.UserAgent(), 512), requestID: cleanText(requestID, 64)}
}

func memberMeta(client db.MspFleetClient, memberID string) map[string]any {
	m := map[string]any{"client_id": client.ID, "membership_id": memberID}
	if client.Name != "" {
		m["client"] = client.Name
	}
	return m
}

func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func audit(ctx context.Context, q *db.Queries, event string, w who, ok bool, meta map[string]any) error {
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	details := string(b)
	return q.InsertAuditLog(ctx, db.InsertAuditLogParams{ID: uuid.NewString(), Event: event, UserID: textOrNil(w.userID), IpAddress: textOrNil(w.ip),
		UserAgent: textOrNil(w.userAgent), RequestID: textOrNil(w.requestID), Details: &details, Success: ok})
}
