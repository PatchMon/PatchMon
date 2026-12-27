package fleet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/google/uuid"
)

const (
	syncPath        = "/api/patchmon/v1/fleet/sync"
	portalTimeout   = 25 * time.Second
	portalAnswerCap = 1 << 20

	defaultRetryAfter = time.Minute
	maxRetryAfter     = 24 * time.Hour
)

var errPortalUnreachable = errors.New("fleet: the portal is not answering")

type portalError struct {
	status int
	code   string
	reason string
	after  time.Duration
}

func (e *portalError) Error() string {
	return fmt.Sprintf("fleet: the portal answered %d %s %s", e.status, e.code, e.reason)
}

// portal is how a home reaches the PatchMon portal.
type portal struct {
	origin string
	http   *http.Client
}

func newPortal() portal {
	c := config.Config{PortalHandoffURL: strings.TrimSpace(os.Getenv("PORTAL_HANDOFF_URL"))}
	hc := netguard.OperatorClient(portalTimeout)
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return portal{origin: c.ClientPortalURL(), http: hc}
}

type syncRequest struct {
	Proof          string `json:"proof"`
	ProductVersion string `json:"product_version"`
	Family         bool   `json:"family"`
	Members        []any  `json:"members"`
}

type syncLicence struct {
	MembershipID string  `json:"membership_id"`
	Want         string  `json:"want"`
	InstallID    string  `json:"install_id"`
	SecretHash   string  `json:"secret_hash"`
	Label        *string `json:"label"`
	Claim        bool    `json:"claim"`
}

type syncEnd struct {
	MembershipID string `json:"membership_id"`
	Want         string `json:"want"`
	EndReason    string `json:"end_reason"`
}

type syncAnswer struct {
	Members []memberAnswer `json:"members"`
	Family  *familyAnswer  `json:"family"`
}

type memberAnswer struct {
	MembershipID string  `json:"membership_id"`
	State        string  `json:"state"`
	Reason       *string `json:"reason"`
	Claim        *struct {
		Code string `json:"code"`
	} `json:"claim"`
}

type familyAnswer struct {
	ReadAt      time.Time      `json:"read_at"`
	Hosts       int32          `json:"hosts"`
	HomeHosts   int32          `json:"home_hosts"`
	MinHosts    int32          `json:"min_hosts"`
	BilledHosts int32          `json:"billed_hosts"`
	Pool        *int32         `json:"pool"`
	Members     []familyMember `json:"members"`
}

type familyMember struct {
	MembershipID   string     `json:"membership_id"`
	Hosts          int32      `json:"hosts"`
	LastReportedAt *time.Time `json:"last_reported_at"`
	Suspended      bool       `json:"suspended"`
}

var (
	portalStates  = []string{licenceWaiting, licenceIssued, licenceEnded, notHandled}
	portalReasons = []string{whyOverdue, whyReview, whyUnavailable, whyBusy, whySuspended, whyMismatch, whyCloud}
)

// known leaves out words that this version does not know, so that no text from outside gets into the database or the audit log.
func (a memberAnswer) known() memberAnswer {
	if !slices.Contains(portalStates, a.State) {
		a.State = ""
	}
	if !slices.Contains(portalReasons, deref(a.Reason)) {
		a.Reason = nil
	}
	return a
}

func (f *familyAnswer) valid() bool {
	if f.ReadAt.IsZero() || !validCounts(f.Hosts, f.HomeHosts, f.MinHosts, f.BilledHosts) || (f.Pool != nil && !validCounts(*f.Pool)) {
		return false
	}
	for _, m := range f.Members {
		if uuid.Validate(m.MembershipID) != nil || !validCounts(m.Hosts) {
			return false
		}
	}
	return true
}

func (p portal) sync(ctx context.Context, in syncRequest) (*syncAnswer, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.origin+syncPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PatchMon/"+config.DefaultVersion)
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errPortalUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, portalAnswerCap+1))
	if err != nil || len(raw) > portalAnswerCap {
		return nil, fmt.Errorf("%w: unreadable answer", errPortalUnreachable)
	}
	if resp.StatusCode == http.StatusOK {
		var out syncAnswer
		if json.Unmarshal(raw, &out) != nil || out.Members == nil {
			return nil, fmt.Errorf("%w: the answer is not the expected JSON", errPortalUnreachable)
		}
		for i, m := range out.Members {
			out.Members[i] = m.known()
		}
		if out.Family != nil && !out.Family.valid() {
			out.Family = nil
		}
		return &out, nil
	}
	var refusal struct {
		Error      string `json:"error"`
		Reason     string `json:"reason"`
		RetryAfter *int   `json:"retry_after"`
	}
	_ = json.Unmarshal(raw, &refusal)
	pe := &portalError{status: resp.StatusCode, code: knownCode(refusal.Error), reason: knownCode(refusal.Reason), after: defaultRetryAfter}
	secs, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if refusal.RetryAfter != nil {
		secs, err = *refusal.RetryAfter, nil
	}
	if err == nil && secs > 0 {
		pe.after = min(time.Duration(min(secs, int(maxRetryAfter/time.Second)))*time.Second, maxRetryAfter)
	}
	return nil, pe
}

// knownCode keeps text from outside out of the log unless it looks like a code.
func knownCode(v string) string {
	if len(v) > 64 || strings.Trim(v, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		return unknown
	}
	return v
}
