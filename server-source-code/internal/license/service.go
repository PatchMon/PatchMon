package license

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// Sources of a stored document.
const (
	SourceNone        = "none"
	SourceOnline      = "online"
	SourceFile        = "file"
	SourceEnvFile     = "env_file"
	SourceProvisioned = "provisioned"
)

// FlowError is a refusal from a licence flow, mapped to an HTTP response by the handler.
type FlowError struct {
	Status  int
	Code    string
	Message string
	Extra   map[string]any

	refused         string
	rulesOutRefusal bool
	notYetValid     bool
}

func (e *FlowError) Error() string { return e.Message }

func flowErr(status int, code, msg string) *FlowError {
	return &FlowError{Status: status, Code: code, Message: msg}
}

// Auditor records licence audit events.
type Auditor interface {
	Record(ctx context.Context, e store.AuditEntry) error
}

// Deps are the optional collaborators of the Service.
type Deps struct {
	Enc   *util.Encryption
	Audit Auditor
	// HTTP replaces the client for the licence service.
	HTTP *http.Client
}

// SetDeps wires encryption and auditing.
func (s *Service) SetDeps(d Deps) {
	s.enc = d.Enc
	s.audit = d.Audit
	if d.HTTP != nil {
		s.client.http = d.HTTP
	}
}

func (s *Service) record(ctx context.Context, userID, event string, ok bool, meta map[string]any) {
	if s.audit == nil {
		return
	}
	if err := s.audit.Record(ctx, store.AuditEntry{Event: event, ActorUserID: userID, Success: ok, Metadata: meta}); err != nil {
		s.log.Debug("licence audit write failed", "event", event, "error", err)
	}
}

func docMeta(v Verified, source string) map[string]any {
	m := map[string]any{"source": source}
	if v.Payload != nil {
		m["licence_id"] = v.Payload.LicenceID
		m["doc_id"] = v.Payload.DocID
		m["plan"] = v.Payload.Plan
		m["expires"] = v.Payload.Expires
		m["kid"] = v.Kid
	}
	return m
}

func licenceManaged() *FlowError {
	return flowErr(http.StatusForbidden, "license_managed", "The licence on this server is managed by PatchMon Cloud")
}

func (s *Service) guardMutation(ctx context.Context) error {
	if inWorkspace(ctx) {
		return managedElsewhere()
	}
	if s.cfg.AdminMode || (s.registry != nil && hostctx.EntryFromContext(ctx) == nil) {
		return licenceManaged()
	}
	if s.cfg.File != "" {
		return flowErr(http.StatusConflict, "license_env_managed", "The licence is supplied by PATCHMON_LICENSE_FILE")
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	if st.Source == SourceProvisioned {
		return licenceManaged()
	}
	return nil
}

func (s *Service) severalContexts() bool { return s.registry != nil || s.cfg.MultiContext }

func errNoFilesHere() *FlowError {
	return flowErr(http.StatusForbidden, "license_upload_unavailable", "Licence files cannot be used on a server with several contexts.")
}

func (s *Service) guardUpload(ctx context.Context) error {
	if err := s.guardMutation(ctx); err != nil {
		return err
	}
	if s.severalContexts() {
		return errNoFilesHere()
	}
	return nil
}

func (s *Service) guardOnline(ctx context.Context) error {
	if err := s.guardMutation(ctx); err != nil {
		return err
	}
	if !s.cfg.OnlineAvailable() {
		return flowErr(http.StatusConflict, "license_online_disabled", "Online activation is turned off on this server")
	}
	return nil
}

func (s *Service) installIdentity(ctx context.Context) (*store.InstallIdentity, error) {
	id, err := s.store.InstallIdentity(ctx)
	if err == nil {
		return id, nil
	}
	created, ensureErr := s.store.EnsureInstallIdentity(ctx)
	if ensureErr != nil {
		return nil, ensureErr
	}
	if created {
		s.record(ctx, "", "install_id.regenerated", true, nil)
	}
	return s.store.InstallIdentity(ctx)
}

func fingerprint(id *store.InstallIdentity, clusterID string) string {
	h := sha256.New()
	h.Write([]byte("pmfp1\x00" + id.InstallID + "\x00" + id.FirstSeenAt.UTC().Format(time.RFC3339) + "\x00" + clusterID))
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) usage(ctx context.Context) (*usageBody, error) {
	u, err := s.store.Usage(ctx)
	if err != nil {
		return nil, err
	}
	out := &usageBody{ActiveHosts30d: u.ActiveHosts30d, TotalHosts: u.TotalHosts, ActiveUsers: u.ActiveUsers, ByPlatform: u.ByPlatform}
	if c, err := s.store.OverLimit(ctx); err != nil {
		return nil, err
	} else if c.ReadOnly > 0 {
		sum := s.summarise(c, nil)
		out.ReadOnlyHosts = sum.Hosts
		out.ReadOnlySince = rfc3339(sum.Since)
		out.ReadOnlyWarningAt = rfc3339(sum.WarningAt)
		out.ReadOnlyRemovalAt = rfc3339(sum.RemovalAt)
	}
	by := map[string]int{}
	err = s.store.Read(ctx, func(tx store.SeatTx) error {
		for _, l := range registeredLimits() {
			if l.Usage == nil || l.Key != l.Module {
				continue
			}
			n, err := l.Usage(ctx, tx)
			if err != nil {
				return err
			}
			by[l.Key] = n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	elsewhere, err := s.Elsewhere(ctx)
	if err != nil {
		return nil, err
	}
	out.ActiveHosts30d += elsewhere.ActiveHosts30d
	out.TotalHosts += elsewhere.TotalHosts
	out.ActiveUsers += elsewhere.ActiveUsers
	out.ByPlatform = added(out.ByPlatform, elsewhere.ByPlatform)
	for key := range by {
		by[key] += elsewhere.Limits[key]
	}
	if len(by) > 0 {
		out.ByModule = by
	}
	return out, nil
}

func (s *Service) descriptor(ctx context.Context) (installDescriptor, *store.InstallIdentity, error) {
	id, err := s.installIdentity(ctx)
	if err != nil {
		return installDescriptor{}, nil, err
	}
	u, err := s.usage(ctx)
	if err != nil {
		return installDescriptor{}, nil, err
	}
	return installDescriptor{
		InstallID:           id.InstallID,
		InstallFingerprint:  fingerprint(id, s.store.ClusterIdentifier(ctx)),
		ProductVersion:      s.cfg.ProductVersion,
		AcceptedKids:        AcceptedKids(s.keyring),
		AcceptedDocVersions: licfmt.Versions(),
		Usage:               u,
	}, id, nil
}

func (s *Service) verifyNew(ctx context.Context, token string) (Verified, error) {
	id, err := s.installIdentity(ctx)
	if err != nil {
		return Verified{}, err
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return Verified{}, err
	}
	in := verifyInput{token: token, keyring: s.keyring, installID: id.InstallID, now: s.now().UTC()}
	if st.HighWaterAt != nil {
		in.highWater = *st.HighWaterAt
	}
	if st.ClockHighWaterAt != nil {
		in.clockHighWater = *st.ClockHighWaterAt
	}
	v := evaluate(in)
	if v.Reason == ReasonClockRollback && v.Payload.Issued.After(in.highWater) && !in.now.Before(v.Payload.Issued.Add(-startTolerance)) {
		in.clockHighWater = time.Time{}
		v = evaluate(in)
	}
	return v, nil
}

const reasonWrongMode = "wrong_mode"

func (s *Service) verifyNewMode(ctx context.Context, token, mode string) (Verified, error) {
	v, err := s.verifyNew(ctx, token)
	if err != nil || v.Payload == nil {
		return v, err
	}
	wrongClass := licfmt.ClassOffline
	if mode == licfmt.ModeOffline {
		wrongClass = licfmt.ClassOnline
	}
	if v.Payload.Mode != mode || v.Class == wrongClass {
		return Verified{State: StateInvalid, Reason: reasonWrongMode}, nil
	}
	return v, nil
}

// markSeen keeps a refused expired licence from passing for a new one after the clock is set back.
func (s *Service) markSeen(ctx context.Context, v Verified) {
	if v.State != StateReadOnly || v.Reason == ReasonClockRollback {
		return
	}
	if err := s.store.AdvanceDocumentHighWater(ctx, v.Payload.Issued); err != nil {
		s.log.Warn("licence issue mark not stored", "error", err)
	}
}

func (s *Service) uploadRefusal(v Verified) *FlowError {
	if v.Reason == ReasonClockRollback {
		return flowErr(http.StatusUnprocessableEntity, ReasonClockRollback, "The server clock is behind the last licence check. If the clock is wrong, correct it and try again. If it is right, send us a new licence request and upload the new file.")
	}
	code := v.Reason
	if v.State == StateReadOnly || code == "" {
		code = string(licfmt.CodeExpired)
	}
	return flowErr(http.StatusUnprocessableEntity, code, s.uploadMessage(code))
}

const (
	documentRejected = "activation_document_rejected"
	clockSlowText    = "This server's clock is wrong: it is more than 5 minutes slow. Correct the clock, then "
)

func rejectedDocument(v Verified) *FlowError {
	fe := flowErr(http.StatusBadGateway, documentRejected, "The licence service returned a document this server cannot verify")
	if v.Reason == string(licfmt.CodeNotYetValid) {
		fe.notYetValid = true
		fe.Message = clockSlowText + "try again."
	}
	return fe
}

// afterSpentCode words a refusal for a claim or trial code, which the licence service has already used up.
func afterSpentCode(err error) error {
	var fe *FlowError
	if errors.As(err, &fe) && fe.notYetValid {
		fe.Message = clockSlowText + "go back to the PatchMon portal and choose Connect my server again."
	}
	return err
}

func rejectedRenewal(fe *FlowError) string {
	if fe.notYetValid {
		return "clock_slow"
	}
	return "refresh_document_rejected"
}

func (s *Service) uploadMessage(code string) string {
	if code == reasonWrongMode {
		if !offlineFiles(s.keyring) {
			return "This is not an offline licence file. Activate the licence with its key."
		}
		return "This is not an offline licence file. Activate the licence with its key, or ask us for an offline licence file."
	}
	switch licfmt.Code(code) {
	case licfmt.CodeUnknownKid:
		return "This licence was signed with a key this version does not trust. Upgrade PatchMon."
	case licfmt.CodeWrongInstall:
		return "This licence belongs to a different PatchMon server."
	case licfmt.CodeExpired:
		return "This licence has expired. If its end date is still ahead, the clock on this server is wrong: correct it before you ask for a new file."
	case licfmt.CodeNotYetValid:
		return "This licence is not valid yet."
	case licfmt.CodeBadSignature, licfmt.CodeNonCanonical, licfmt.CodeUnknownField, licfmt.CodeMalformed, licfmt.CodeClassViolation:
		return "This licence file is damaged or has been edited."
	case licfmt.CodeUnsupportedVersion:
		return "This licence needs a newer version of PatchMon."
	}
	return "This licence could not be verified."
}

func (s *Service) saveDocument(ctx context.Context, doc store.StoredDocument) error {
	return s.saveDocumentAt(ctx, doc, nil)
}

func (s *Service) saveDocumentAt(ctx context.Context, doc store.StoredDocument, atRevision *int64) error {
	if doc.VerifiedAt.IsZero() {
		doc.VerifiedAt = s.now().UTC()
	}
	var err error
	if atRevision != nil {
		err = s.store.StoreDocumentAtRevision(ctx, *atRevision, doc)
	} else {
		err = s.store.StoreDocument(ctx, doc)
	}
	if err != nil {
		return err
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	s.HostsChanged(ctx)
	return nil
}

func storedFrom(v Verified, token, source string) store.StoredDocument {
	return store.StoredDocument{
		Source:    source,
		Token:     token,
		DocID:     v.Payload.DocID,
		LicenceID: v.Payload.LicenceID,
		Kid:       v.Kid,
		IssuedAt:  v.Payload.Issued,
		ExpiresAt: v.Payload.Expires,
	}
}

// Upload verifies and stores an offline licence file.
func (s *Service) Upload(ctx context.Context, userID, text string) error {
	if err := s.guardUpload(ctx); err != nil {
		return err
	}
	token := strings.TrimSpace(text)
	if token == "" {
		return flowErr(http.StatusBadRequest, "malformed", "Licence file is empty")
	}
	v, err := s.verifyNewMode(ctx, token, licfmt.ModeOffline)
	if err != nil {
		return err
	}
	if !v.Usable() {
		fe := s.uploadRefusal(v)
		s.markSeen(ctx, v)
		s.record(ctx, userID, "license.upload_rejected", false, map[string]any{"code": fe.Code})
		return fe
	}
	doc := storedFrom(v, token, SourceFile)
	doc.UpdatedByUserID = userID
	if prev, held, err := s.heldLicence(ctx); err == nil && prev.ActivationTokenEnc != "" && !held.Provided() {
		doc.LicenceKeyEnc, doc.LicenceKeyHint = prev.LicenceKeyEnc, prev.LicenceKeyHint
		doc.ActivationID, doc.ActivationTokenEnc = prev.ActivationID, prev.ActivationTokenEnc
	}
	if err := s.saveDocument(ctx, doc); err != nil {
		return err
	}
	s.record(ctx, userID, "license.uploaded", true, docMeta(v, SourceFile))
	return nil
}

var reLicenceKey = regexp.MustCompile(`^PMK1-?[0-9A-Za-z -]{20,80}$`)

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// normaliseLicenceKey mirrors the licence server's secrets.NormaliseLicenceKey, so two spellings of one key compare equal.
func normaliseLicenceKey(in string) (string, bool) {
	const prefix, bodyLen = "PMK1", 32
	if len(in) > 80 {
		return "", false
	}
	var b strings.Builder
	for _, r := range strings.ToUpper(in) {
		switch {
		case r == ' ' || r == '-' || r == '\t':
		case r == 'I' || r == 'L':
			b.WriteByte('1')
		case r == 'O':
			b.WriteByte('0')
		case r < 128 && strings.IndexByte(crockford, byte(r)) >= 0:
			b.WriteRune(r)
		default:
			return "", false
		}
	}
	k := b.String()
	if len(k) == bodyLen {
		k = prefix + k
	}
	if len(k) != len(prefix)+bodyLen || !strings.HasPrefix(k, prefix) {
		return "", false
	}
	return k, true
}

func sameLicenceKey(a, b string) bool {
	na, oka := normaliseLicenceKey(a)
	nb, okb := normaliseLicenceKey(b)
	if oka && okb {
		return na == nb
	}
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}

func keyHint(key string) string {
	k := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(key))
	if len(k) < 4 {
		return ""
	}
	return k[len(k)-4:]
}

func clampRefresh(t, now time.Time) time.Time {
	lo, hi := now.Add(time.Hour), now.Add(48*time.Hour)
	if t.Before(lo) {
		return lo
	}
	if t.After(hi) {
		return hi
	}
	return t
}

func (s *Service) encrypt(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if s.enc == nil {
		return "", errors.New("encryption is not available")
	}
	return s.enc.Encrypt(v)
}

var supportTiers = []string{"community", "standard", "priority"}

func supportTier(v string) string {
	if slices.Contains(supportTiers, v) {
		return v
	}
	return ""
}

func noticesJSON(n []Notice) []byte {
	if len(n) == 0 {
		return nil
	}
	b, _ := json.Marshal(n)
	return b
}

// Activate binds an online licence key to this install.
func (s *Service) Activate(ctx context.Context, userID, key string) error {
	if err := s.guardOnline(ctx); err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if !reLicenceKey.MatchString(strings.ToUpper(key)) {
		return flowErr(http.StatusBadRequest, "invalid_request", "Enter a licence key in the form PMK1-XXXX-XXXX")
	}
	if err := s.activateWith(ctx, userID, key, SourceOnline, nil); err != nil {
		s.record(ctx, userID, "license.activation_failed", false, map[string]any{"key_hint": keyHint(key), "code": codeOf(err)})
		return err
	}
	return nil
}

func codeOf(err error) string {
	var fe *FlowError
	if errors.As(err, &fe) {
		return fe.Code
	}
	return "internal_error"
}

// staleActivation is returned when an activation succeeded but license_state moved on before it could be stored.
type staleActivation struct {
	token     string
	licenceID string
	key       string
	doc       store.StoredDocument
}

func (e *staleActivation) Error() string { return "licence state changed while activating" }

func (e *staleActivation) Unwrap() error { return store.ErrLicenseRevisionChanged }

func (s *Service) activateWith(ctx context.Context, userID, key, source string, atRevision *int64) error {
	d, _, err := s.descriptor(ctx)
	if err != nil {
		return err
	}
	resp, err := s.client.activate(ctx, key, d)
	if err != nil {
		return mapServerError(err)
	}
	v, err := s.storeActivation(ctx, userID, key, source, resp, atRevision)
	if err != nil {
		return err
	}
	s.record(ctx, userID, "license.activated", true, mergeMeta(docMeta(v, source), map[string]any{"key_hint": keyHint(key)}))
	return nil
}

func (s *Service) storeActivation(ctx context.Context, userID, key, source string, resp *activationResponse, atRevision *int64) (Verified, error) {
	v, err := s.verifyNewMode(ctx, resp.Licence.Token, licfmt.ModeOnline)
	if err != nil {
		return Verified{}, err
	}
	if !v.Usable() {
		return Verified{}, rejectedDocument(v)
	}
	keyEnc, err := s.encrypt(key)
	if err != nil {
		return Verified{}, err
	}
	tokEnc, err := s.encrypt(resp.ActivationToken)
	if err != nil {
		return Verified{}, err
	}
	next := clampRefresh(resp.RefreshAfter, s.now().UTC())
	doc := storedFrom(v, resp.Licence.Token, source)
	doc.LicenceKeyEnc, doc.LicenceKeyHint = keyEnc, keyHint(key)
	doc.ActivationID, doc.ActivationTokenEnc = resp.ActivationID, tokEnc
	doc.NextRefreshAt = &next
	doc.ServerNotices = noticesJSON(resp.Notices)
	doc.SupportTier = supportTier(resp.SupportTier)
	if doc.SupportTier == "" {
		if st, err := s.store.State(ctx); err == nil && s.heldLicenceID(ctx, st) == v.Payload.LicenceID {
			doc.SupportTier = supportTier(st.SupportTier)
		}
	}
	doc.UpdatedByUserID = userID
	if err := s.saveDocumentAt(ctx, doc, atRevision); err != nil {
		if errors.Is(err, store.ErrLicenseRevisionChanged) {
			return Verified{}, &staleActivation{token: resp.ActivationToken, licenceID: v.Payload.LicenceID, key: key, doc: doc}
		}
		return Verified{}, err
	}
	return v, nil
}

var reClaimCode = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func checkClaimCode(code string, entered bool) error {
	if reClaimCode.MatchString(code) {
		return nil
	}
	if entered {
		return flowErr(http.StatusBadRequest, "invalid_claim_code", "This claim code is not valid")
	}
	return claimErr("claim_invalid")
}

// ClaimInfo describes the licence behind a claim code without spending it.
type ClaimInfo struct {
	LicenceIDHint string     `json:"licence_id_hint"`
	Licensee      string     `json:"licensee"`
	PlanKey       string     `json:"plan_key"`
	PlanLabel     *string    `json:"plan_label"`
	TermEnd       *time.Time `json:"term_end"`
	CodeExpiresAt *time.Time `json:"code_expires_at"`
}

// InspectClaim asks the licence service what a claim code would install on this server.
func (s *Service) InspectClaim(ctx context.Context, code string, entered bool) (*ClaimInfo, error) {
	if err := s.guardOnline(ctx); err != nil {
		return nil, err
	}
	code = strings.TrimSpace(code)
	if err := checkClaimCode(code, entered); err != nil {
		return nil, err
	}
	id, err := s.installIdentity(ctx)
	if err != nil {
		return nil, err
	}
	info, err := s.client.inspectClaim(ctx, code, id.InstallID)
	if err != nil {
		return nil, mapClaimError(err)
	}
	info.LicenceIDHint = cleanClaimText(info.LicenceIDHint)
	info.Licensee = cleanClaimText(info.Licensee)
	info.PlanKey = cleanClaimText(info.PlanKey)
	if info.PlanLabel != nil {
		label := cleanClaimText(*info.PlanLabel)
		info.PlanLabel = &label
		if label == "" {
			info.PlanLabel = nil
		}
	}
	return info, nil
}

const claimTextMaxRunes = 80

func cleanClaimText(v string) string {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, v))
	if r := []rune(v); len(r) > claimTextMaxRunes {
		return strings.TrimSpace(string(r[:claimTextMaxRunes-1])) + "…"
	}
	return v
}

// RedeemClaim installs the licence behind a single-use claim code from the client portal.
func (s *Service) RedeemClaim(ctx context.Context, userID, code string, entered bool) error {
	if err := s.guardOnline(ctx); err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	err := checkClaimCode(code, entered)
	if err == nil {
		err = provisionLockErr(s.store.WithProvisionLock(ctx, func(ctx context.Context) error {
			return s.redeemClaim(ctx, userID, code)
		}))
	}
	if err != nil {
		s.record(ctx, userID, "license.claimed", false, map[string]any{"code": codeOf(err)})
	}
	return err
}

func (s *Service) redeemClaim(ctx context.Context, userID, code string) error {
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	held := s.heldLicenceID(ctx, st)
	d, _, err := s.descriptor(ctx)
	if err != nil {
		return err
	}
	resp, err := s.client.redeemClaim(ctx, code, d)
	if err != nil {
		return mapClaimError(err)
	}
	key := strings.TrimSpace(resp.LicenceKey)
	if !reLicenceKey.MatchString(strings.ToUpper(key)) {
		s.log.Warn("licence service returned no usable licence key with the claim")
		key = ""
	}
	v, err := s.storeActivation(ctx, userID, key, SourceOnline, &resp.activationResponse, &st.Revision)
	var stale *staleActivation
	if errors.As(err, &stale) {
		v, err = s.settleStaleClaim(ctx, stale)
	}
	if err != nil {
		return afterSpentCode(err)
	}
	s.record(ctx, userID, "license.claimed", true, mergeMeta(docMeta(v, SourceOnline), map[string]any{"key_hint": keyHint(key)}))
	if !s.sameHeldLicence(ctx, held) {
		s.releasePrevious(ctx, st)
	}
	return nil
}

func (s *Service) settleStaleClaim(ctx context.Context, stale *staleActivation) (Verified, error) {
	changed := flowErr(http.StatusConflict, "license_state_changed", "The licence changed while this was being installed. Go back to the PatchMon portal and choose Connect my server again.")
	cur, err := s.store.State(ctx)
	if err != nil {
		return Verified{}, err
	}
	if cur.Source != stale.doc.Source || !s.holdsLicence(ctx, cur, stale.key, stale.licenceID) {
		s.releaseActivation(ctx, stale.token, "")
		return Verified{}, changed
	}
	if err := s.saveDocumentAt(ctx, stale.doc, &cur.Revision); err != nil {
		if errors.Is(err, store.ErrLicenseRevisionChanged) {
			return Verified{}, changed
		}
		return Verified{}, err
	}
	return s.verifyNew(ctx, stale.doc.Token)
}

func claimErr(code string) *FlowError {
	if code == "claim_invalid" {
		return flowErr(http.StatusGone, code, "This licence link is not valid")
	}
	return flowErr(http.StatusGone, code, "This link has expired or was already used. Go back to the PatchMon portal and choose Connect my server again.")
}

func mapClaimError(err error) error {
	var se *serverError
	if errors.As(err, &se) {
		switch se.Code {
		case "claim_invalid", "claim_expired", "claim_used":
			return claimErr(se.Code)
		}
	}
	return mapServerError(err)
}

func mergeMeta(a, b map[string]any) map[string]any {
	for k, v := range b {
		a[k] = v
	}
	return a
}

func mapServerError(err error) error {
	if errors.Is(err, errUnreachable) {
		return flowErr(http.StatusBadGateway, "license_server_unreachable", "The licence service could not be reached")
	}
	var se *serverError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case "activation_refused":
		return flowErr(http.StatusUnprocessableEntity, se.Code, "That licence key was not accepted")
	case "licence_inactive":
		fe := flowErr(http.StatusUnprocessableEntity, se.Code, "That licence is not active")
		fe.Extra = map[string]any{"reason": se.Reason}
		fe.refused, fe.rulesOutRefusal = refusalOf(err), rulesOutRefusal(err)
		return fe
	case "licence_bound_elsewhere":
		fe := flowErr(http.StatusConflict, se.Code, "That licence is already in use on another PatchMon server")
		fe.rulesOutRefusal = rulesOutRefusal(err)
		return fe
	case "no_acceptable_key", "unsupported_doc_version":
		fe := flowErr(http.StatusUnprocessableEntity, "no_acceptable_key", "Upgrade PatchMon to use this licence")
		fe.rulesOutRefusal = rulesOutRefusal(err)
		return fe
	case "rate_limited":
		fe := flowErr(http.StatusTooManyRequests, se.Code, "Too many attempts. Try again later.")
		if se.RetryAfter > 0 {
			fe.Extra = map[string]any{"retry_after": int(se.RetryAfter.Seconds())}
		}
		return fe
	case "trial_unavailable":
		return flowErr(http.StatusConflict, se.Code, "This server has already had a trial, or already holds a paid licence")
	case "invalid_code":
		fe := flowErr(http.StatusBadRequest, se.Code, "That code is not correct")
		if se.AttemptsRemaining != nil {
			fe.Extra = map[string]any{"attempts_remaining": *se.AttemptsRemaining}
		}
		return fe
	case "verification_expired":
		return flowErr(http.StatusGone, se.Code, "The code has expired. Start the trial again.")
	case "release_limit":
		return flowErr(http.StatusTooManyRequests, se.Code, "This licence has been moved too often this month. Contact support.")
	case "service_unavailable":
		return flowErr(http.StatusServiceUnavailable, "license_service_unavailable", "The licence service is not available right now. Try again later.")
	}
	return flowErr(http.StatusBadGateway, "license_server_error", "The licence service refused the request")
}

func mapTrialError(err error) error {
	mapped := mapServerError(err)
	var fe *FlowError
	if errors.As(mapped, &fe) && fe.Code == "license_service_unavailable" {
		return flowErr(http.StatusServiceUnavailable, "trial_service_unavailable", "Trials are not available right now. Try again later, or contact us.")
	}
	return mapped
}

// Refresh renews an online licence now.
func (s *Service) Refresh(ctx context.Context) error {
	if err := s.guardOnline(ctx); err != nil {
		return err
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	if st.Source != SourceOnline && st.Source != SourceProvisioned {
		return flowErr(http.StatusConflict, "license_not_online", "This licence does not renew online")
	}
	return s.refresh(ctx, st)
}

func (s *Service) refresh(ctx context.Context, st *store.LicenseState) error {
	_, err := s.renew(ctx, st)
	return err
}

// renew renews the licence in st. kept is false when what the licence service said could not be stored, for example because something else changed the stored state meanwhile.
func (s *Service) renew(ctx context.Context, st *store.LicenseState) (kept bool, err error) {
	kept = true
	now := s.now().UTC()
	refused, _ := splitRefreshError(st.LastRefreshError)
	fail := func(msg string, count bool, blocked string, next time.Time) {
		if count && st.RefreshFailures == 0 {
			s.record(ctx, "", "license.refresh_failing", false, map[string]any{"error": msg})
		}
		if err := s.store.RecordRefreshFailure(ctx, st.Revision, store.RefreshFailure{Error: joinRefreshError(refused, msg), CountFailure: count, BlockedReason: blocked, NextRefreshAt: next}); err != nil {
			kept = false
			if !errors.Is(err, store.ErrLicenseRevisionChanged) {
				s.log.Warn("could not record licence refresh failure", "error", err)
			}
		}
		s.EvictHost(hostctx.TenantHostKey(ctx))
	}
	token, err := s.decrypt(st.ActivationTokenEnc)
	if err != nil || token == "" {
		if st.LicenceKeyEnc != "" {
			return s.reactivate(ctx, st)
		}
		fail("activation token unavailable", false, "", now.Add(24*time.Hour))
		return kept, flowErr(http.StatusConflict, "license_not_online", "This licence can no longer renew online")
	}
	d, _, err := s.descriptor(ctx)
	if err != nil {
		return kept, err
	}
	resp, err := s.client.refresh(ctx, token, d)
	if err != nil {
		var se *serverError
		switch {
		case errors.As(err, &se) && se.Code == "activation_unknown":
			if st.LicenceKeyEnc != "" {
				return s.reactivate(ctx, st)
			}
			fail(renewalUnknownActivation, false, "", now.Add(24*time.Hour))
		case errors.As(err, &se) && se.Code == "licence_inactive" && se.Reason == "revoked" && st.Source == SourceProvisioned:
			s.clearRevoked(ctx, st)
		case errors.As(err, &se) && se.Code == "licence_inactive":
			if r := refusalOf(err); r != "" || rulesOutRefusal(err) {
				refused = r
			}
			fail(inactiveError(se.Reason), false, "", now.Add(24*time.Hour))
		case errors.As(err, &se) && (se.Code == "no_acceptable_key" || se.Code == "unsupported_doc_version"):
			if rulesOutRefusal(err) {
				refused = ""
			}
			fail(renewalUpgradeRequired, false, "", now.Add(24*time.Hour))
		case errors.As(err, &se) && (se.Status == http.StatusTooManyRequests || se.Status == http.StatusServiceUnavailable):
			fail(busyError(se.Code), false, "", now.Add(clampDur(se.RetryAfter, time.Minute, 6*time.Hour)))
		default:
			fail("unreachable", true, "", now.Add(backoff(st.RefreshFailures+1)))
		}
		return kept, mapServerError(err)
	}
	v, err := s.verifyNewMode(ctx, resp.Licence.Token, licfmt.ModeOnline)
	if err != nil {
		return kept, err
	}
	if !v.Usable() {
		fe := rejectedDocument(v)
		fail(rejectedRenewal(fe), true, "", now.Add(backoff(st.RefreshFailures+1)))
		return kept, fe
	}
	next := clampRefresh(resp.RefreshAfter, now)
	doc := storedFrom(v, resp.Licence.Token, st.Source)
	doc.VerifiedAt = now
	doc.NextRefreshAt = &next
	doc.ServerNotices = noticesJSON(resp.Notices)
	doc.SupportTier = supportTier(resp.SupportTier)
	prev := s.verified(ctx, hostctx.TenantHostKey(ctx))
	if err := s.store.StoreRefreshed(ctx, st.Revision, doc); err != nil {
		if errors.Is(err, store.ErrLicenseRevisionChanged) {
			return false, nil
		}
		return false, err
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	if termsChanged(prev.Payload, v.Payload) {
		s.record(ctx, "", "license.refreshed", true, docMeta(v, st.Source))
		s.HostsChanged(ctx)
	}
	return kept, nil
}

func termsChanged(a, b *licfmt.Payload) bool {
	if a == nil || b == nil {
		return a != b
	}
	return a.Plan != b.Plan || !a.TermEnd.Equal(b.TermEnd) || a.OverLimit != b.OverLimit ||
		!slices.Equal(a.Modules, b.Modules) || !maps.Equal(a.Limits, b.Limits) || !capEqual(a.MaxHosts, b.MaxHosts)
}

func capEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func (s *Service) reactivate(ctx context.Context, st *store.LicenseState) (kept bool, err error) {
	key, err := s.decrypt(st.LicenceKeyEnc)
	if err != nil || key == "" {
		return true, flowErr(http.StatusConflict, "license_not_online", "The stored licence key cannot be read. Enter it again.")
	}
	err = s.activateWith(ctx, "", key, st.Source, &st.Revision)
	var stale *staleActivation
	if errors.As(err, &stale) {
		s.settleStaleReactivation(ctx, stale)
		return false, nil
	}
	var fe *FlowError
	if errors.As(err, &fe) && fe.Code == "licence_inactive" && fe.Extra["reason"] == "revoked" && st.Source == SourceProvisioned {
		s.clearRevoked(ctx, st)
		return true, err
	}
	if fe == nil {
		return true, err
	}
	refused, _ := splitRefreshError(st.LastRefreshError)
	if fe.refused != "" || fe.rulesOutRefusal {
		refused = fe.refused
	}
	failure := store.RefreshFailure{BlockedReason: st.RefreshBlockedReason}
	if st.NextRefreshAt != nil {
		failure.NextRefreshAt = *st.NextRefreshAt
	}
	switch fe.Code {
	case "licence_bound_elsewhere":
		failure = store.RefreshFailure{Error: joinRefreshError(refused, fe.Code), BlockedReason: blockedElsewhere, NextRefreshAt: s.now().UTC().Add(24 * time.Hour)}
	case documentRejected:
		msg := rejectedRenewal(fe)
		if st.RefreshFailures == 0 {
			s.record(ctx, "", "license.refresh_failing", false, map[string]any{"error": msg})
		}
		failure = store.RefreshFailure{Error: joinRefreshError(refused, msg), CountFailure: true, NextRefreshAt: s.now().UTC().Add(backoff(st.RefreshFailures + 1))}
	case "licence_inactive", "no_acceptable_key":
		msg := renewalUpgradeRequired
		if fe.Code == "licence_inactive" {
			reason, _ := fe.Extra["reason"].(string)
			msg = inactiveError(reason)
		}
		if failure.Error = joinRefreshError(refused, msg); failure.Error == st.LastRefreshError {
			return true, err
		}
	default:
		return true, err
	}
	ferr := s.store.RecordRefreshFailure(ctx, st.Revision, failure)
	if ferr != nil && !errors.Is(ferr, store.ErrLicenseRevisionChanged) {
		s.log.Warn("could not record licence refresh failure", "error", ferr)
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	return ferr == nil, err
}

// settleStaleReactivation keeps a reactivation that lost a race when the context still holds the same licence,
// since the licence server has just replaced the stored activation with it; otherwise it releases it.
func (s *Service) settleStaleReactivation(ctx context.Context, stale *staleActivation) {
	cur, err := s.store.State(ctx)
	if err != nil {
		return
	}
	if cur.Source != stale.doc.Source || !s.holdsLicence(ctx, cur, stale.key, stale.licenceID) {
		s.releaseActivation(ctx, stale.token, "")
		return
	}
	if err := s.saveDocumentAt(ctx, stale.doc, &cur.Revision); err != nil && !errors.Is(err, store.ErrLicenseRevisionChanged) {
		s.log.Warn("reactivated licence not stored", "error", err)
	}
}

func (s *Service) holdsLicence(ctx context.Context, st *store.LicenseState, key, licenceID string) bool {
	if held, err := s.decrypt(st.LicenceKeyEnc); err == nil && held != "" && sameLicenceKey(held, key) {
		return true
	}
	return licenceID != "" && s.heldLicenceID(ctx, st) == licenceID
}

// releaseActivation gives an activation back. A provided licence ends for good with that, so a copy of the server that joined a fleet, which is on another cluster than joinedOn, leaves it alone.
func (s *Service) releaseActivation(ctx context.Context, token, joinedOn string) {
	if token == "" {
		return
	}
	if joinedOn != "" && joinedOn != s.store.ClusterIdentifier(ctx) {
		s.log.Info("a provided licence was not released, because this database is not on the cluster that joined the fleet")
		return
	}
	id, err := s.installIdentity(ctx)
	if err != nil {
		return
	}
	if err := s.client.release(ctx, token, id.InstallID); err != nil {
		s.log.Info("licence activation was not released", "error", err)
	}
}

func (s *Service) clearRevoked(ctx context.Context, st *store.LicenseState) {
	licenceID := s.heldLicenceID(ctx, st)
	if err := s.store.ClearAtRevision(ctx, st.Revision); err != nil {
		if !errors.Is(err, store.ErrLicenseRevisionChanged) {
			s.log.Warn("revoked licence not cleared", "error", err)
		}
		return
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	s.record(ctx, "", "license.revoked", true, map[string]any{"source": st.Source, "licence_id": licenceID, "key_hint": st.LicenceKeyHint})
	s.HostsChanged(ctx)
}

func clampDur(d, lo, hi time.Duration) time.Duration {
	if d < lo {
		return lo
	}
	if d > hi {
		return hi
	}
	return d
}

func backoff(failures int) time.Duration {
	d := 5 * time.Minute
	for i := 1; i < failures && d < 6*time.Hour; i++ {
		d *= 2
	}
	return clampDur(d, 5*time.Minute, 6*time.Hour)
}

func (s *Service) decrypt(v string) (string, error) {
	if v == "" {
		return "", nil
	}
	if s.enc == nil {
		return "", errors.New("encryption is not available")
	}
	return s.enc.Decrypt(v)
}

// Release removes the licence from this context, releasing an online binding unless localOnly.
func (s *Service) Release(ctx context.Context, userID string, localOnly bool) error {
	if err := s.guardMutation(ctx); err != nil {
		return err
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	if st.Source == SourceProvisioned {
		return flowErr(http.StatusForbidden, "license_managed", "The licence on this server is managed by PatchMon Cloud")
	}
	_, held, err := s.heldLicence(ctx)
	if err != nil {
		return err
	}
	if inFleet, err := s.heldByFleet(ctx, held); err != nil {
		return err
	} else if inFleet {
		return flowErr(http.StatusConflict, "leave_fleet_instead", "This licence is provided through a fleet. Leave the fleet instead.")
	}
	// Releasing would end the licence for good, and without a fleet nobody knows whether another server still uses it.
	localOnly = localOnly || held.Provided()
	if st.ActivationTokenEnc != "" && !localOnly && s.cfg.OnlineAvailable() {
		token, _ := s.decrypt(st.ActivationTokenEnc)
		if token != "" {
			id, err := s.installIdentity(ctx)
			if err != nil {
				return err
			}
			if err := s.client.release(ctx, token, id.InstallID); err != nil {
				var se *serverError
				if !errors.As(err, &se) || se.Code != "activation_unknown" {
					return mapServerError(err)
				}
			}
		}
	}
	if err := s.store.Clear(ctx, userID); err != nil {
		return err
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	s.record(ctx, userID, "license.released", true, map[string]any{"source": st.Source, "local_only": localOnly})
	s.HostsChanged(ctx)
	return nil
}

// TrialStarted is the reply to a trial request.
type TrialStarted struct {
	TrialRequestID        string    `json:"trial_request_id"`
	VerificationExpiresAt time.Time `json:"verification_expires_at"`
	CodeLength            int       `json:"code_length"`
}

var reEmail = regexp.MustCompile(`^[^@\s]{1,64}@[^@\s]{1,189}\.[^@\s]{2,}$`)

// StartTrial asks the licence service to email a trial code.
func (s *Service) StartTrial(ctx context.Context, userID, email string) (*TrialStarted, error) {
	if err := s.guardOnline(ctx); err != nil {
		return nil, err
	}
	email = strings.TrimSpace(email)
	if len(email) > 254 || !reEmail.MatchString(email) {
		return nil, flowErr(http.StatusBadRequest, "invalid_request", "Enter a valid email address")
	}
	d, _, err := s.descriptor(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.startTrial(ctx, email, d)
	if err != nil {
		return nil, mapTrialError(err)
	}
	exp := resp.VerificationExpiresAt.UTC()
	if err := s.store.SetPendingTrial(ctx, resp.TrialRequestID, &exp, email); err != nil {
		return nil, err
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	s.record(ctx, userID, "license.trial_requested", true, nil)
	return &TrialStarted{TrialRequestID: resp.TrialRequestID, VerificationExpiresAt: exp, CodeLength: resp.CodeLength}, nil
}

// CancelTrial forgets the pending trial request so the trial can be started again.
func (s *Service) CancelTrial(ctx context.Context, userID string) error {
	if err := s.guardMutation(ctx); err != nil {
		return err
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	if st.TrialRequestID == "" {
		return nil
	}
	if err := s.store.SetPendingTrial(ctx, "", nil, ""); err != nil {
		return err
	}
	s.EvictHost(hostctx.TenantHostKey(ctx))
	s.record(ctx, userID, "license.trial_cancelled", true, nil)
	return nil
}

var reTrialCode = regexp.MustCompile(`^[0-9]{6}$`)

// VerifyTrial exchanges the emailed code for a trial licence.
func (s *Service) VerifyTrial(ctx context.Context, userID, code string) error {
	if err := s.guardOnline(ctx); err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	if !reTrialCode.MatchString(code) {
		return flowErr(http.StatusBadRequest, "invalid_code", "Enter the 6-digit code from the email")
	}
	st, err := s.store.State(ctx)
	if err != nil {
		return err
	}
	if st.TrialRequestID == "" {
		return flowErr(http.StatusGone, "verification_expired", "There is no trial waiting for a code. Start the trial again.")
	}
	id, err := s.installIdentity(ctx)
	if err != nil {
		return err
	}
	resp, err := s.client.verifyTrial(ctx, st.TrialRequestID, code, id.InstallID)
	if err != nil {
		var se *serverError
		if errors.As(err, &se) && (se.Code == "verification_expired" || se.Status == http.StatusNotFound) {
			_ = s.store.SetPendingTrial(ctx, "", nil, "")
			s.EvictHost(hostctx.TenantHostKey(ctx))
		}
		return mapTrialError(err)
	}
	v, err := s.verifyNewMode(ctx, resp.Licence.Token, licfmt.ModeOnline)
	if err != nil {
		return err
	}
	if !v.Usable() {
		return afterSpentCode(rejectedDocument(v))
	}
	tokEnc, err := s.encrypt(resp.ActivationToken)
	if err != nil {
		return err
	}
	doc := storedFrom(v, resp.Licence.Token, SourceOnline)
	doc.ActivationID, doc.ActivationTokenEnc = resp.ActivationID, tokEnc
	if !resp.RefreshAfter.IsZero() {
		next := clampRefresh(resp.RefreshAfter, s.now().UTC())
		doc.NextRefreshAt = &next
	}
	doc.UpdatedByUserID = userID
	if err := s.saveDocument(ctx, doc); err != nil {
		return err
	}
	s.record(ctx, userID, "license.trial_started", true, docMeta(v, SourceOnline))
	return nil
}

// RequestFile is the offline licence request an admin sends to PatchMon.
type RequestFile struct {
	Type                string     `json:"type"`
	V                   int        `json:"v"`
	InstallID           string     `json:"install_id"`
	InstallFingerprint  string     `json:"install_fingerprint"`
	ProductVersion      string     `json:"product_version"`
	AcceptedKids        []string   `json:"accepted_kids"`
	AcceptedDocVersions []int      `json:"accepted_doc_versions"`
	Hostname            string     `json:"hostname,omitempty"`
	Usage               *usageBody `json:"usage"`
	GeneratedAt         string     `json:"generated_at"`
}

const requestFileType = "patchmon-licence-request"

// BuildRequestFile builds the offline licence request for this context.
func (s *Service) BuildRequestFile(ctx context.Context, hostname string) (*RequestFile, error) {
	if inWorkspace(ctx) {
		return nil, managedElsewhere()
	}
	if s.severalContexts() {
		return nil, errNoFilesHere()
	}
	d, _, err := s.descriptor(ctx)
	if err != nil {
		return nil, err
	}
	return newRequestFile(d, hostname, s.now()), nil
}

func newRequestFile(d installDescriptor, hostname string, now time.Time) *RequestFile {
	generated, _ := licfmt.FormatTime(now.UTC().Truncate(time.Second))
	return &RequestFile{
		Type:                requestFileType,
		V:                   1,
		InstallID:           d.InstallID,
		InstallFingerprint:  d.InstallFingerprint,
		ProductVersion:      d.ProductVersion,
		AcceptedKids:        d.AcceptedKids,
		AcceptedDocVersions: d.AcceptedDocVersions,
		Hostname:            hostname,
		Usage:               d.Usage,
		GeneratedAt:         generated,
	}
}

// LoadEnvFile stores the licence named by PATCHMON_LICENSE_FILE when it changed; single-context only.
func (s *Service) LoadEnvFile(ctx context.Context) {
	if s.cfg.File == "" {
		return
	}
	info, err := os.Stat(s.cfg.File)
	if err != nil {
		s.log.Warn("PATCHMON_LICENSE_FILE cannot be read", "error", err)
		return
	}
	mtime := info.ModTime().UTC().Truncate(time.Millisecond)
	st, err := s.store.State(ctx)
	if err != nil {
		s.log.Warn("licence state unavailable", "error", err)
		return
	}
	if st.Source == SourceEnvFile && st.EnvFileMtime != nil && st.EnvFileMtime.Equal(mtime) {
		return
	}
	if info.Size() > 16<<10 {
		s.log.Warn("PATCHMON_LICENSE_FILE is larger than 16 KiB; ignoring it")
		return
	}
	raw, err := os.ReadFile(s.cfg.File)
	if err != nil {
		s.log.Warn("PATCHMON_LICENSE_FILE cannot be read", "error", err)
		return
	}
	token := strings.TrimSpace(string(raw))
	v, err := s.verifyNewMode(ctx, token, licfmt.ModeOffline)
	if err != nil {
		s.log.Warn("licence state unavailable", "error", err)
		return
	}
	if v.State == StateInvalid || v.State == StateUnlicensed {
		s.log.Warn("PATCHMON_LICENSE_FILE does not hold a licence this server accepts", "code", v.Reason)
		return
	}
	if !v.Usable() && (v.Reason == ReasonClockRollback || s.verified(ctx, "").Usable()) {
		s.log.Warn("PATCHMON_LICENSE_FILE is not usable now and was not loaded", "code", s.uploadRefusal(v).Code)
		s.markSeen(ctx, v)
		return
	}
	doc := storedFrom(v, token, SourceEnvFile)
	doc.EnvFileMtime = &mtime
	if err := s.saveDocument(ctx, doc); err != nil {
		s.log.Warn("could not store the licence from PATCHMON_LICENSE_FILE", "error", err)
		return
	}
	s.record(ctx, "", "license.env_file_loaded", true, docMeta(v, SourceEnvFile))
}

// Sweep is the periodic per-context licence maintenance; it reports whether an online refresh is due.
func (s *Service) Sweep(ctx context.Context, host string) bool {
	now := s.now().UTC()
	if inWorkspace(ctx) {
		s.prune(ctx, now)
		return false
	}
	if err := s.store.AdvanceClockHighWater(ctx, now); err != nil {
		s.log.Debug("licence clock mark not advanced", "error", err)
	}
	if host == "" && s.registry == nil {
		s.LoadEnvFile(ctx)
	}
	s.prune(ctx, now)
	// The counts of the workspaces are kept fresh here, for the moment one of them cannot be read.
	if _, err := s.Elsewhere(ctx); err != nil {
		s.log.Warn("the hosts of the workspaces were not counted", "error", err)
	}
	before := s.verified(ctx, host).State
	s.EvictHost(host)
	after := s.verified(ctx, host).State
	if before != after {
		s.record(ctx, "", "license.state_changed", true, map[string]any{"from": string(before), "to": string(after)})
	}
	s.sweepReadOnly(ctx, host)
	st, err := s.store.State(ctx)
	return err == nil && s.refreshDue(st, now)
}

// longestRefreshWait is above every wait that clampRefresh, backoff and the renewal failures store. A longer one was stored while the clock was wrong.
const longestRefreshWait = 49 * time.Hour

func (s *Service) prune(ctx context.Context, now time.Time) {
	if now.Minute() < 15 && now.Hour() == 3 {
		if err := s.store.Prune(ctx); err != nil {
			s.log.Debug("licence prune failed", "error", err)
		}
	}
}

func (s *Service) refreshDue(st *store.LicenseState, now time.Time) bool {
	return s.cfg.OnlineAvailable() &&
		(st.Source == SourceOnline || st.Source == SourceProvisioned) &&
		st.RefreshBlockedReason == "" && st.NextRefreshAt != nil && (!st.NextRefreshAt.After(now) || st.NextRefreshAt.Sub(now) > longestRefreshWait)
}

// RefreshIfDue renews an online licence when it is still due; run from the per-context refresh task.
func (s *Service) RefreshIfDue(ctx context.Context) {
	if inWorkspace(ctx) {
		return
	}
	st, err := s.store.State(ctx)
	if err != nil || !s.refreshDue(st, s.now().UTC()) {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if st.Source == SourceProvisioned {
		err = s.store.WithProvisionLock(rctx, func(lctx context.Context) error {
			st, err := s.store.State(lctx)
			if err != nil || !s.refreshDue(st, s.now().UTC()) {
				return err
			}
			return s.refresh(lctx, st)
		})
		if errors.Is(err, store.ErrProvisionBusy) {
			s.log.Debug("licence refresh skipped: a licence delivery holds the lock")
			return
		}
		if errors.Is(err, store.ErrProvisionPoolTooSmall) {
			host := hostctx.TenantHostKey(rctx)
			if _, warned := s.poolWarned.LoadOrStore(host, true); !warned {
				s.log.Warn("licence refresh runs without the provisioning lock: the context's database pool is below 2 connections (HOST_POOL_MAX_CONNS)", "context", host)
			}
			err = s.refresh(rctx, st)
		}
	} else {
		err = s.refresh(rctx, st)
	}
	if err != nil {
		s.log.Info("licence refresh did not complete", "error", err)
	}
}

// RecordPoolUsage stores the pool state the upstream cveapi response reported in X-Lookups-Included, X-Lookups-Used and X-Lookups-Reset, for a registered pooled limit only.
func (s *Service) RecordPoolUsage(ctx context.Context, key string, h http.Header) error {
	if !isPooledLimit(key) {
		return fmt.Errorf("%q is not a registered pooled limit", key)
	}
	usedRaw := strings.TrimSpace(h.Get("X-Lookups-Used"))
	if usedRaw == "" {
		return nil
	}
	used, err := strconv.Atoi(usedRaw)
	if err != nil || used < 0 {
		return fmt.Errorf("invalid X-Lookups-Used %q", usedRaw)
	}
	u := store.PoolUsage{Key: key, Used: used}
	if v, err := strconv.Atoi(strings.TrimSpace(h.Get("X-Lookups-Included"))); err == nil && v >= 0 {
		u.Included = &v
	}
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(h.Get("X-Lookups-Reset"))); err == nil {
		t = t.UTC()
		u.ResetAt = &t
	}
	ctx, _ = s.holder(ctx, "")
	return s.store.RecordPoolUsage(ctx, u)
}

func isPooledLimit(key string) bool {
	for _, l := range registeredLimits() {
		if l.Key == key && l.Pooled {
			return true
		}
	}
	return false
}
