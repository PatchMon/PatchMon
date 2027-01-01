package license

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const testClaimCode = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestClientRedeemClaimSendsAFlatBody(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/claims/redeem" || r.Header.Get("Authorization") != "" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"activation_id": "act_1", "activation_token": "tok_1", "licence": map[string]string{"token": "doc"},
			"refresh_after": time.Now().UTC(), "licence_key": "PMK1-ABCD-EFGH-JKMN-PQRS",
		})
	}))
	t.Cleanup(srv.Close)
	c := newClient(Config{ServerURL: srv.URL, allowLocalHTTP: true})
	d := installDescriptor{InstallID: "inst_1", InstallFingerprint: "fp", ProductVersion: "2.2.0", AcceptedKids: []string{"on-1"}, AcceptedDocVersions: []int{2}}
	resp, err := c.redeemClaim(context.Background(), testClaimCode, d)
	if err != nil {
		t.Fatal(err)
	}
	if body["code"] != testClaimCode || body["install_id"] != "inst_1" || body["install_fingerprint"] != "fp" || body["product_version"] != "2.2.0" {
		t.Fatalf("request body %v", body)
	}
	if _, nested := body["install"]; nested {
		t.Fatalf("descriptor must be flat, got %v", body)
	}
	if resp.LicenceKey != "PMK1-ABCD-EFGH-JKMN-PQRS" || resp.ActivationID != "act_1" || resp.ActivationToken != "tok_1" || resp.Licence.Token != "doc" {
		t.Fatalf("response %+v", resp)
	}
}

func TestMapClaimError(t *testing.T) {
	cases := []struct {
		in     error
		status int
		code   string
	}{
		{&serverError{Status: 410, Code: "claim_invalid"}, http.StatusGone, "claim_invalid"},
		{&serverError{Status: 410, Code: "claim_expired"}, http.StatusGone, "claim_expired"},
		{&serverError{Status: 410, Code: "claim_used"}, http.StatusGone, "claim_used"},
		{&serverError{Status: 403, Code: "licence_inactive"}, http.StatusUnprocessableEntity, "licence_inactive"},
		{&serverError{Status: 409, Code: "licence_bound_elsewhere"}, http.StatusConflict, "licence_bound_elsewhere"},
		{&serverError{Status: 422, Code: "unsupported_doc_version"}, http.StatusUnprocessableEntity, "no_acceptable_key"},
		{&serverError{Status: 429, Code: "rate_limited"}, http.StatusTooManyRequests, "rate_limited"},
		{errUnreachable, http.StatusBadGateway, "license_server_unreachable"},
	}
	for _, c := range cases {
		var fe *FlowError
		if !errors.As(mapClaimError(c.in), &fe) || fe.Status != c.status || fe.Code != c.code {
			t.Errorf("%v: got %+v, want %d %s", c.in, fe, c.status, c.code)
		}
	}
	if claimErr("claim_invalid").Message != "This licence link is not valid" {
		t.Errorf("invalid message %q", claimErr("claim_invalid").Message)
	}
}

type fakeClaimServer struct {
	*httptest.Server
	licenceID atomic.Value
	fail      atomic.Value
	redeems   atomic.Int32
	releases  atomic.Int32
	mu        sync.Mutex
	released  []string
	tokens    atomic.Int32
	inspects  atomic.Int32
	onRedeem  atomic.Value
	tier      atomic.Value
	signDoc   func(*licfmt.Payload) string
	installID string
}

func claimFixture(t *testing.T) (*Service, context.Context, *store.LicenseStore, *recordingAuditor, *fakeClaimServer) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	registerEE(t)
	t.Setenv("AI_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}
	kr, priv := testKey(t)
	st := store.NewLicenseStore(d)
	ctx := hostctx.WithDB(context.Background(), d)
	id, err := st.InstallIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeClaimServer{installID: id.InstallID, signDoc: func(p *licfmt.Payload) string { return sign(t, priv, p) }}
	f.licenceID.Store(testLicenceID)
	f.fail.Store("")
	f.tier.Store("")
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/release" {
			f.releases.Add(1)
			f.mu.Lock()
			f.released = append(f.released, r.Header.Get("Authorization"))
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/v1/claims/inspect" {
			f.inspects.Add(1)
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["code"] != testClaimCode || in["install_id"] != id.InstallID {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusGone)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": "claim_invalid"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"licence_id_hint": "0001", "licensee": "Example Ltd", "plan_key": "pro", "plan_label": "Pro",
				"term_end": "2027-12-19T00:00:00Z", "code_expires_at": "2026-12-19T18:00:00Z",
			})
			return
		}
		if r.URL.Path != "/v1/claims/redeem" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.redeems.Add(1)
		if hook, _ := f.onRedeem.Load().(func()); hook != nil {
			hook()
		}
		if code, _ := f.fail.Load().(string); code != "" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusGone)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
			return
		}
		now := time.Now().UTC().Truncate(time.Second)
		p := payload([]string{"core", "macos"}, 30)
		p.LicenceID = f.licenceID.Load().(string)
		p.InstallID, p.Issued, p.NotBefore = id.InstallID, now.Add(-time.Minute), now.Add(-time.Minute)
		p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
		n := f.tokens.Add(1)
		body := map[string]any{
			"activation_id": "act_claim", "activation_token": "tok_claim_" + string(rune('0'+n)),
			"licence": map[string]string{"token": signOnline(t, priv, p)}, "refresh_after": now.Add(24 * time.Hour),
			"licence_key": testKeyText,
		}
		if tier, _ := f.tier.Load().(string); tier != "" {
			body["support_tier"] = tier
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(f.Close)
	svc := NewService(st, kr, nil, Config{ServerURL: f.URL, Online: true, allowLocalHTTP: true, ProductVersion: "2.2.0"}, nil)
	a := &recordingAuditor{}
	svc.SetDeps(Deps{Enc: enc, Audit: a})
	return svc, ctx, st, a, f
}

func TestRedeemClaimStoresTheLicenceAndKey(t *testing.T) {
	svc, ctx, st, audit, f := claimFixture(t)
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Source != SourceOnline || state.ActivationID != "act_claim" || state.ActivationTokenEnc == "" || state.LicenceKeyHint != "6789" || state.NextRefreshAt == nil {
		t.Fatalf("state after claim %+v", state)
	}
	if got := svc.verified(ctx, "").State; got != StateActive {
		t.Fatalf("licence after claim: %s", got)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("released %d times with nothing held", f.releases.Load())
	}
	if len(audit.events) != 1 || audit.events[0] != "license.claimed" || !audit.oks[0] {
		t.Fatalf("audit %v %v", audit.events, audit.oks)
	}
}

func TestRedeemClaimReleasesOnlyWhenTheLicenceChanges(t *testing.T) {
	svc, ctx, _, _, f := claimFixture(t)
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("same licence released %d times", f.releases.Load())
	}
	f.licenceID.Store(otherLicenceID)
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.released) != 1 || f.released[0] != "Bearer tok_claim_2" {
		t.Fatalf("released %v, want the previous activation once", f.released)
	}
}

func TestRedeemClaimRefusalsAreMappedAndAudited(t *testing.T) {
	svc, ctx, st, audit, f := claimFixture(t)
	if err := svc.RedeemClaim(ctx, "", "not-a-claim", false); flowCode(err) != "claim_invalid" {
		t.Fatalf("malformed code: %v", err)
	}
	if f.redeems.Load() != 0 {
		t.Fatalf("malformed code reached the licence server")
	}
	f.fail.Store("claim_used")
	err := svc.RedeemClaim(ctx, "", testClaimCode, false)
	var fe *FlowError
	if !errors.As(err, &fe) || fe.Status != http.StatusGone || fe.Code != "claim_used" {
		t.Fatalf("used code: %v", err)
	}
	state, serr := st.State(ctx)
	if serr != nil {
		t.Fatal(serr)
	}
	if state.Token != "" || state.ActivationTokenEnc != "" {
		t.Fatalf("refused claim stored a licence: %+v", state)
	}
	if len(audit.events) != 2 || audit.events[0] != "license.claimed" || audit.events[1] != "license.claimed" || audit.oks[0] || audit.oks[1] {
		t.Fatalf("audit %v %v", audit.events, audit.oks)
	}
}

func TestRedeemClaimRefusedWhenTheLicenceIsManaged(t *testing.T) {
	svc := NewService(nil, nil, nil, Config{AdminMode: true}, nil)
	if err := svc.RedeemClaim(context.Background(), "", testClaimCode, false); flowCode(err) != "license_managed" {
		t.Fatalf("admin mode: %v", err)
	}
}

func TestCheckClaimCodeWording(t *testing.T) {
	if err := checkClaimCode(testClaimCode, true); err != nil {
		t.Fatalf("valid code: %v", err)
	}
	var fe *FlowError
	if !errors.As(checkClaimCode("short", true), &fe) || fe.Status != http.StatusBadRequest || fe.Code != "invalid_claim_code" || fe.Message != "This claim code is not valid" {
		t.Fatalf("entered: %+v", fe)
	}
	if !errors.As(checkClaimCode("short", false), &fe) || fe.Status != http.StatusGone || fe.Code != "claim_invalid" {
		t.Fatalf("link: %+v", fe)
	}
}

func TestClientInspectClaim(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/claims/inspect" {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"licence_id_hint": "0001", "licensee": "Example Ltd", "plan_key": "pro", "plan_label": "Pro",
			"term_end": "2027-12-19T00:00:00Z", "code_expires_at": "2026-12-19T18:00:00Z",
		})
	}))
	t.Cleanup(srv.Close)
	info, err := newClient(Config{ServerURL: srv.URL, allowLocalHTTP: true}).inspectClaim(context.Background(), testClaimCode, "inst_1")
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["code"] != testClaimCode || body["install_id"] != "inst_1" {
		t.Fatalf("request body %v", body)
	}
	if info.Licensee != "Example Ltd" || info.PlanLabel == nil || *info.PlanLabel != "Pro" || info.PlanKey != "pro" || info.LicenceIDHint != "0001" || info.TermEnd == nil || info.CodeExpiresAt == nil {
		t.Fatalf("info %+v", info)
	}
}

func TestInspectClaimDoesNotSpendOrStore(t *testing.T) {
	svc, ctx, st, audit, f := claimFixture(t)
	info, err := svc.InspectClaim(ctx, testClaimCode, false)
	if err != nil {
		t.Fatal(err)
	}
	if info.Licensee != "Example Ltd" || info.PlanLabel == nil || *info.PlanLabel != "Pro" {
		t.Fatalf("info %+v", info)
	}
	if _, err := svc.InspectClaim(ctx, "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", false); flowCode(err) != "claim_invalid" {
		t.Fatalf("unknown code: %v", err)
	}
	if _, err := svc.InspectClaim(ctx, "short", true); flowCode(err) != "invalid_claim_code" {
		t.Fatalf("malformed entered code: %v", err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if f.redeems.Load() != 0 || f.inspects.Load() != 2 || state.Token != "" || len(audit.events) != 0 {
		t.Fatalf("redeems %d inspects %d token %q audit %v", f.redeems.Load(), f.inspects.Load(), state.Token, audit.events)
	}
}

func TestRedeemClaimReleasesTheNewActivationWhenStateMovesOn(t *testing.T) {
	svc, ctx, st, audit, f := claimFixture(t)
	f.onRedeem.Store(func() {
		future := time.Now().UTC().Add(10 * time.Minute)
		if err := st.SetPendingTrial(ctx, "tr_race", &future, "admin@example.invalid"); err != nil {
			t.Error(err)
		}
	})
	err := svc.RedeemClaim(ctx, "", testClaimCode, false)
	var fe *FlowError
	if !errors.As(err, &fe) || fe.Status != http.StatusConflict || fe.Code != "license_state_changed" {
		t.Fatalf("concurrent store: %v", err)
	}
	state, serr := st.State(ctx)
	if serr != nil {
		t.Fatal(serr)
	}
	if state.Token != "" || state.ActivationTokenEnc != "" || state.TrialRequestID != "tr_race" {
		t.Fatalf("state after the race %+v", state)
	}
	f.mu.Lock()
	released := append([]string{}, f.released...)
	f.mu.Unlock()
	if len(released) != 1 || released[0] != "Bearer tok_claim_1" {
		t.Fatalf("released %v, want the new activation", released)
	}
	if len(audit.events) != 1 || audit.oks[0] {
		t.Fatalf("audit %v %v", audit.events, audit.oks)
	}
}

func TestClientInspectClaimKeepsANullPlanLabel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"licence_id_hint":"7ZQ4","licensee":"Example Ltd","plan_key":"custom","plan_label":null,"term_end":"2027-12-19T00:00:00Z","code_expires_at":"2026-12-19T18:00:00Z"}`))
	}))
	t.Cleanup(srv.Close)
	info, err := newClient(Config{ServerURL: srv.URL, allowLocalHTTP: true}).inspectClaim(context.Background(), testClaimCode, "inst_1")
	if err != nil {
		t.Fatal(err)
	}
	if info.PlanKey != "custom" || info.PlanLabel != nil {
		t.Fatalf("info %+v", info)
	}
	raw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"plan_label":null`) {
		t.Fatalf("plan_label not passed on as null: %s", raw)
	}
}

func TestRedeemClaimKeepsTheNewActivationWhenTheSameLicenceWasStoredMeanwhile(t *testing.T) {
	svc, ctx, st, audit, f := claimFixture(t)
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	f.onRedeem.Store(func() {
		future := time.Now().UTC().Add(10 * time.Minute)
		if err := st.SetPendingTrial(ctx, "tr_race", &future, "admin@example.invalid"); err != nil {
			t.Error(err)
		}
	})
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatalf("same licence stored meanwhile: %v", err)
	}
	if f.releases.Load() != 0 {
		t.Fatalf("released %d activations for the same licence", f.releases.Load())
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := svc.decrypt(state.ActivationTokenEnc)
	if err != nil || tok != "tok_claim_2" {
		t.Fatalf("stored activation token %q, %v; want the new one", tok, err)
	}
	if len(audit.events) != 2 || !audit.oks[1] {
		t.Fatalf("audit %v %v", audit.events, audit.oks)
	}
}

func TestCleanClaimText(t *testing.T) {
	long := strings.Repeat("a", 100)
	cases := map[string]string{
		"  Example Ltd  ":               "Example Ltd",
		"Exa\u202Emple\u2066 Ltd\u2069": "Example Ltd",
		"Line\none\ttab\x00":            "Lineonetab",
		"zero\u200Bwidth\uFEFF":         "zerowidth",
		long:                            strings.Repeat("a", 79) + "…",
		"Café Société":                  "Café Société",
	}
	for in, want := range cases {
		if got := cleanClaimText(in); got != want {
			t.Errorf("cleanClaimText(%q) = %q, want %q", in, got, want)
		}
	}
	if n := len([]rune(cleanClaimText(long))); n != claimTextMaxRunes {
		t.Errorf("capped length %d runes", n)
	}
}

func TestSupportTierAcceptsOnlyKnownValues(t *testing.T) {
	for in, want := range map[string]string{"community": "community", "standard": "standard", "priority": "priority", "": "", "gold": "", "Priority": ""} {
		if got := supportTier(in); got != want {
			t.Errorf("supportTier(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestActivationResponseCarriesTheSupportTier(t *testing.T) {
	var r activationResponse
	if err := json.Unmarshal([]byte(`{"activation_id":"a","support_tier":"standard"}`), &r); err != nil || r.SupportTier != "standard" {
		t.Fatalf("support tier %q, %v", r.SupportTier, err)
	}
	if err := json.Unmarshal([]byte(`{"activation_id":"a"}`), &r); err != nil {
		t.Fatal(err)
	}
}

func TestClaimStoresTheSupportTierAndStatusShowsIt(t *testing.T) {
	svc, ctx, st, _, f := claimFixture(t)
	f.tier.Store("priority")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	state, err := st.State(ctx)
	if err != nil || state.SupportTier != "priority" {
		t.Fatalf("stored support tier %q, %v", state.SupportTier, err)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.SupportTier == nil || *status.SupportTier != "priority" {
		t.Fatalf("status support tier %v", status.SupportTier)
	}
	if macs, ok := status.Seats["macos_agents"].(int); !ok || macs != 0 {
		t.Fatalf("macos_agents %#v", status.Seats["macos_agents"])
	}
	f.tier.Store("")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	status, err = svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.SupportTier == nil || *status.SupportTier != "priority" {
		t.Fatalf("last known support tier not kept after a response without one: %v", status.SupportTier)
	}
	f.tier.Store("standard")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	if state, err := st.State(ctx); err != nil || state.SupportTier != "standard" {
		t.Fatalf("support tier after a new value %q, %v", state.SupportTier, err)
	}
	if err := st.Clear(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if state, err := st.State(ctx); err != nil || state.SupportTier != "" {
		t.Fatalf("support tier after clearing %q, %v", state.SupportTier, err)
	}
}

func TestSupportTierFollowsTheLicence(t *testing.T) {
	svc, ctx, st, _, f := claimFixture(t)
	tier := func() string {
		t.Helper()
		state, err := st.State(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return state.SupportTier
	}
	f.tier.Store("priority")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	state, err := st.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	next := now.Add(24 * time.Hour)
	if err := st.StoreRefreshed(ctx, state.Revision, store.StoredDocument{Token: state.Token, IssuedAt: now, NextRefreshAt: &next}); err != nil {
		t.Fatal(err)
	}
	if got := tier(); got != "priority" {
		t.Fatalf("after a refresh without a tier: %q", got)
	}
	f.tier.Store("")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	if got := tier(); got != "priority" {
		t.Fatalf("after the same licence was activated again without a tier: %q", got)
	}
	f.licenceID.Store(otherLicenceID)
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	if got := tier(); got != "" {
		t.Fatalf("an activation of a different licence without a tier kept %q", got)
	}
}

func TestUploadingADifferentLicenceDropsTheSupportTier(t *testing.T) {
	svc, ctx, _, _, f := claimFixture(t)
	f.tier.Store("priority")
	if err := svc.RedeemClaim(ctx, "", testClaimCode, false); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	p := payload([]string{"core"}, 30)
	p.LicenceID, p.DocID = otherLicenceID, "ldoc_00000000000000000000000009"
	p.InstallID, p.Issued, p.NotBefore = f.installID, now.Add(-time.Minute), now.Add(-time.Minute)
	p.Expires, p.TermEnd = now.Add(30*24*time.Hour), now.Add(30*24*time.Hour)
	if err := svc.Upload(ctx, "", f.signDoc(p)); err != nil {
		t.Fatal(err)
	}
	status, err := svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Licence == nil || status.Licence.LicenceID != otherLicenceID {
		t.Fatalf("uploaded licence not current: %+v", status.Licence)
	}
	if status.SupportTier != nil {
		t.Fatalf("a different licence inherited the support tier %q", *status.SupportTier)
	}
}
