package fleet

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

const (
	lookupPath = "/fleet-link/lookup"
	joinPath   = "/fleet-link/join"
	reportPath = "/fleet-link/report"
	leavePath  = "/fleet-link/leave"

	smallBodyLimit  = 8 << 10
	reportBodyLimit = 128 << 10
	answerLimit     = 16 << 10

	reportEvery    = 5 * time.Minute
	minReportEvery = time.Minute
	maxReportEvery = time.Hour

	summaryVersion = 1
	maxLabels      = 1000
	maxCount       = 10_000_000

	codeRefusedByHome = "fleet_refused"

	ownerOwn      = "own"
	ownerNone     = "none"
	ownerProvided = "provided"
	unknown       = "unknown"

	sharedClients = "client_totals"
)

var (
	reVersion = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,64}$`)

	licenceStates = []string{string(license.StateUnlicensed), string(license.StateActive), string(license.StateGrace), string(license.StateReadOnly), string(license.StateInvalid)}
	licenceOwners = []string{ownerOwn, ownerNone, ownerProvided}

	// shared is what a member sends, as named to the person who joins it. Change it with summary and joinRequest.
	// sharedClients comes on top while the member shares the totals of its clients.
	shared = []string{"address", "install_id", "version", "licence", "host_counts", "outdated_hosts", "security_updates"}
)

type licenceInfo struct {
	State string `json:"state"`
	Owner string `json:"owner"`
}

type hostCounts struct {
	Total     int32 `json:"total"`
	Active30d int32 `json:"active_30d"`
	Outdated  int32 `json:"outdated"`
	Security  int32 `json:"security"`
}

type summary struct {
	V               int         `json:"v"`
	Version         string      `json:"version"`
	Licence         licenceInfo `json:"licence"`
	Hosts           hostCounts  `json:"hosts"`
	SecurityUpdates int32       `json:"security_updates"`
	// Labels is nil while the member does not share its clients, and empty when it shares them but has none.
	Labels []clientRow `json:"labels,omitzero"`
}

func validCounts(counts ...int32) bool {
	return !slices.ContainsFunc(counts, func(n int32) bool { return n < 0 || n > maxCount })
}

func (s summary) valid() bool {
	if s.V < summaryVersion || !reVersion.MatchString(s.Version) ||
		!validCounts(s.Hosts.Total, s.Hosts.Active30d, s.Hosts.Outdated, s.Hosts.Security, s.SecurityUpdates) || len(s.Labels) > maxLabels {
		return false
	}
	if slices.ContainsFunc(s.Labels, func(l clientRow) bool {
		return l.Label == "" || cleanText(l.Label, maxNameRunes) != l.Label || !validCounts(l.Hosts, l.Active30d, l.Outdated, l.Security)
	}) {
		return false
	}
	_, fit := withRest(s.Hosts, s.Labels)
	return fit
}

func knownOr(v string, known []string) string {
	if slices.Contains(known, v) {
		return v
	}
	return unknown
}

type lookupRequest struct {
	Secret string `json:"secret"`
	// TokenHash is sent when this server has already sent a join with the code and lost the answer.
	TokenHash string `json:"token_hash,omitempty"`
}

type lookupAnswer struct {
	Name            string    `json:"name"`
	ConfirmsItself  bool      `json:"confirms_itself"`
	LicenceIncluded bool      `json:"licence_included"`
	ExpiresAt       time.Time `json:"expires_at"`
}

type joinRequest struct {
	Secret    string  `json:"secret"`
	TokenHash string  `json:"token_hash"`
	InstallID string  `json:"install_id"`
	Address   *string `json:"address"`
	Summary   summary `json:"summary"`
}

func validAddress(a *string) bool { return a == nil || (*a != "" && cleanAddress(*a) == *a) }

func (r joinRequest) valid() bool {
	return validRandomText(r.Secret, secretBytes) && validHash(r.TokenHash) && licfmt.ValidInstallID(r.InstallID) && validAddress(r.Address) && r.Summary.valid()
}

type joinAnswer struct {
	MembershipID    string `json:"membership_id"`
	Name            string `json:"name"`
	ReportInterval  int    `json:"report_interval"`
	LicenceIncluded bool   `json:"licence_included"`
}

type reportRequest struct {
	Number  int64   `json:"number"`
	ID      string  `json:"id"`
	Address *string `json:"address"`
	Summary summary `json:"summary"`

	LicenceRequest *licenceRequest `json:"licence_request,omitempty"`
}

func (r reportRequest) valid() bool {
	return r.Number > 0 && validRandomText(r.ID, reportIDBytes) && validAddress(r.Address) && r.Summary.valid() && r.LicenceRequest.valid()
}

// reportAnswer is all a home can say to a member. Adding a field here gives a broken-into home more to say.
type reportAnswer struct {
	ReportInterval int    `json:"report_interval,omitempty"`
	Claim          string `json:"claim,omitempty"`
	Removed        bool   `json:"removed,omitempty"`
}

func decodeOne(dec *json.Decoder, v any) error {
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing content")
	}
	return nil
}

func decodeStrict(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	return decodeOne(dec, v)
}

// decodePeer ignores unknown fields, because homes and members are updated at different times.
func decodePeer(r io.Reader, v any) error { return decodeOne(json.NewDecoder(r), v) }
