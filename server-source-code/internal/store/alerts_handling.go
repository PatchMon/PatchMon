package store

import (
	"context"
	"strings"
)

// Alert handling states, in the order the Alerts list groups them.
const (
	HandlingUrgent         = "urgent"
	HandlingUnacknowledged = "unacknowledged"
	HandlingInHand         = "in_hand"
	HandlingSilenced       = "silenced"
	HandlingResolved       = "resolved"
)

// AlertHandlingStates lists every handling state in group order.
var AlertHandlingStates = []string{HandlingUrgent, HandlingUnacknowledged, HandlingInHand, HandlingSilenced, HandlingResolved}

// ParseAlertHandling reads a comma-separated handling filter, keeping known states once each.
func ParseAlertHandling(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		v := strings.ToLower(strings.TrimSpace(part))
		if seen[v] {
			continue
		}
		for _, s := range AlertHandlingStates {
			if v == s {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// Acknowledgement reuses the status=unacknowledged rule (userHandledHistorySQL). The bulk forms are uncorrelated so Postgres
// hashes history once when ranking or filtering every alert; the row forms suit a page of rows.
const (
	acknowledgedRowSQL  = `EXISTS (` + userHandledAlertSQL + `)`
	acknowledgedBulkSQL = `a.id IN (SELECT uh.alert_id FROM alert_history uh WHERE ` + userHandledHistorySQL + `)`
	silencedRowSQL      = `LOWER(COALESCE((SELECT lh.action FROM alert_history lh
            WHERE lh.alert_id = a.id ORDER BY lh.created_at DESC, lh.id DESC LIMIT 1), '')) = 'silenced'`
	silencedBulkSQL = `a.id IN (SELECT sh.alert_id FROM alert_history sh
            WHERE LOWER(sh.action) = 'silenced'
              AND NOT EXISTS (SELECT 1 FROM alert_history later WHERE later.alert_id = sh.alert_id
                  AND (later.created_at > sh.created_at OR (later.created_at = sh.created_at AND later.id > sh.id))))`
)

func handlingCaseSQL(ack, silenced string) string {
	return `CASE
        WHEN a.resolved_at IS NOT NULL OR a.is_active = false THEN 'resolved'
        WHEN NOT ` + ack + ` THEN
            CASE WHEN LOWER(a.severity) IN ('critical', 'error') THEN 'urgent' ELSE 'unacknowledged' END
        WHEN ` + silenced + ` THEN 'silenced'
        ELSE 'in_hand'
    END`
}

func handlingRankSQL(handling string) string {
	return `CASE ` + handling + `
        WHEN 'urgent' THEN 1
        WHEN 'unacknowledged' THEN 2
        WHEN 'in_hand' THEN 3
        WHEN 'silenced' THEN 4
        ELSE 5
    END`
}

var (
	alertHandlingSQL         = handlingCaseSQL(acknowledgedRowSQL, silencedRowSQL)
	alertHandlingBulkSQL     = handlingCaseSQL(acknowledgedBulkSQL, silencedBulkSQL)
	alertHandlingRankSQL     = handlingRankSQL(alertHandlingSQL)
	alertHandlingBulkRankSQL = handlingRankSQL(alertHandlingBulkSQL)
)

// HandlingStateByID returns the handling state of one alert, by the same rule the list uses.
func (s *AlertsStore) HandlingStateByID(ctx context.Context, id string) (string, error) {
	d := s.db.DB(ctx)
	var state string
	err := d.RawQueryRow(ctx, `SELECT `+alertHandlingSQL+` FROM alerts a WHERE a.id = $1`, id).Scan(&state)
	return state, err
}
