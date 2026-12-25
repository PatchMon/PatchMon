package license

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	refusedSuspended = "suspended"
	refusedRevoked   = "revoked"

	renewalUnknownActivation = "activation_unknown"
	renewalUpgradeRequired   = "upgrade_required"
	blockedElsewhere         = "bound_elsewhere"
)

// RefusedRenewal tells licence managers that the licence server refused to renew the licence; it changes no entitlement.
type RefusedRenewal struct {
	Reason         string     `json:"reason"`
	FeaturesActive bool       `json:"features_active"`
	FeaturesEnd    *time.Time `json:"features_end"`
}

func refusalOf(err error) string {
	var se *serverError
	if !errors.As(err, &se) || se.Status != http.StatusForbidden || se.Code != "licence_inactive" {
		return ""
	}
	switch se.Reason {
	case refusedSuspended:
		return refusedSuspended
	case refusedRevoked:
		return refusedRevoked
	}
	return ""
}

// rulesOutRefusal reports whether err is an answer the licence server gives only after checking that the licence is neither suspended nor revoked.
func rulesOutRefusal(err error) bool {
	var se *serverError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code {
	case "licence_inactive":
		return se.Status == http.StatusForbidden && (se.Reason == "term_ended" || se.Reason == "offline_licence")
	case "licence_bound_elsewhere":
		return se.Status == http.StatusConflict
	case "no_acceptable_key", "unsupported_doc_version":
		return se.Status == http.StatusUnprocessableEntity
	}
	return false
}

const unknownCode = "unknown"

func inactiveError(reason string) string {
	switch reason {
	case refusedSuspended, refusedRevoked, "term_ended", "offline_licence":
		return "licence_inactive:" + reason
	}
	return "licence_inactive:" + unknownCode
}

func busyError(code string) string {
	switch code {
	case "rate_limited", "service_unavailable":
		return code
	}
	return unknownCode
}

func refusedPrefix(reason string) string { return "refused_renewal=" + reason + ";" }

// joinRefreshError keeps the refusal in last_refresh_error, so later failures do not lose it and refresh_blocked_reason, which stops renewals, stays unset.
func joinRefreshError(refused, msg string) string {
	for {
		r, rest := splitRefreshError(msg)
		if r == "" {
			break
		}
		msg = rest
	}
	if refused == "" {
		return msg
	}
	return refusedPrefix(refused) + msg
}

func splitRefreshError(stored string) (refused, msg string) {
	for _, r := range []string{refusedSuspended, refusedRevoked} {
		if rest, ok := strings.CutPrefix(stored, refusedPrefix(r)); ok {
			return r, rest
		}
	}
	return "", stored
}

func refusedRenewal(st *store.LicenseState, v Verified) *RefusedRenewal {
	reason, _ := splitRefreshError(st.LastRefreshError)
	if reason == "" {
		return nil
	}
	out := &RefusedRenewal{Reason: reason, FeaturesActive: v.Usable()}
	if v.Payload != nil && v.Reason != ReasonClockRollback {
		end := v.GraceEnds
		out.FeaturesEnd = &end
	}
	return out
}
