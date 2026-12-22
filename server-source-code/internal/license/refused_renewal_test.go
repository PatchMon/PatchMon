package license

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestOnlyAnExact403CountsAsARefusal(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"suspended":            {403, `{"code":"licence_inactive","reason":"suspended"}`, "suspended"},
		"revoked":              {403, `{"code":"licence_inactive","reason":"revoked","detail":"x"}`, "revoked"},
		"term ended":           {403, `{"code":"licence_inactive","reason":"term_ended"}`, ""},
		"no reason":            {403, `{"code":"licence_inactive"}`, ""},
		"another case":         {403, `{"code":"licence_inactive","reason":"Suspended"}`, ""},
		"longer reason":        {403, `{"code":"licence_inactive","reason":"suspended https://evil.example"}`, ""},
		"another code":         {403, `{"code":"forbidden","reason":"suspended"}`, ""},
		"proxy page":           {403, `<html>licence_inactive suspended</html>`, ""},
		"empty 403":            {403, ``, ""},
		"another status":       {422, `{"code":"licence_inactive","reason":"suspended"}`, ""},
		"unauthorised":         {401, `{"code":"licence_inactive","reason":"revoked"}`, ""},
		"server error":         {503, `{"code":"licence_inactive","reason":"revoked"}`, ""},
		"redirect":             {302, `{"code":"licence_inactive","reason":"revoked"}`, ""},
		"success with a claim": {200, `{"code":"licence_inactive","reason":"revoked"}`, ""},
	} {
		c1 := proofClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		_, err := c1.refresh(context.Background(), "tok", installDescriptor{})
		if got := refusalOf(err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		var fe *FlowError
		if errors.As(mapServerError(err), &fe) && fe.refused != c.want {
			t.Errorf("%s: mapped to %q, want %q", name, fe.refused, c.want)
		}
	}
	if refusalOf(errUnreachable) != "" || refusalOf(nil) != "" {
		t.Error("an unreachable server counts as a refusal")
	}
}

func TestRefreshErrorKeepsTheRefusalApartFromTheText(t *testing.T) {
	for _, refused := range []string{"", "suspended", "revoked"} {
		for _, msg := range []string{"", "unreachable", "licence_inactive:suspended", "upgrade_required"} {
			if r, m := splitRefreshError(joinRefreshError(refused, msg)); r != refused || m != msg {
				t.Errorf("%q + %q came back as %q + %q", refused, msg, r, m)
			}
		}
	}
	for _, forged := range []string{refusedPrefix("revoked") + "x", refusedPrefix("suspended") + refusedPrefix("revoked") + "x"} {
		if r, m := splitRefreshError(joinRefreshError("", forged)); r != "" || m != "x" {
			t.Errorf("text from the server became the refusal %q (%q)", r, m)
		}
	}
	if r, _ := splitRefreshError("licence_inactive:suspended"); r != "" {
		t.Errorf("a row from an older version reads as %q", r)
	}
}

func TestRefusedRenewalEndsWhenTheAppStopsTheFeatures(t *testing.T) {
	registerEE(t)
	kr, priv := testKey(t)
	for _, c := range []struct {
		name  string
		grace int
		term  time.Duration
	}{
		{"30 days of grace", 30, 0},
		{"no grace", 0, 0},
		{"term later than the copy", 14, 300 * 24 * time.Hour},
	} {
		p := payload([]string{"core", "macos"}, 30)
		p.GraceDays, p.TermEnd = c.grace, p.Expires.Add(c.term)
		in := verifyInput{token: sign(t, priv, p), keyring: kr, installID: testInstall, now: base.Add(time.Hour)}
		st := &store.LicenseState{LastRefreshError: joinRefreshError("suspended", "unreachable")}
		at := func(now time.Time) (*RefusedRenewal, ModuleState) {
			in.now = now
			v := evaluate(in)
			return refusedRenewal(st, v), merge(nil, v).Module("macos")
		}
		got, _ := at(base.Add(time.Hour))
		if got == nil || got.Reason != "suspended" || !got.FeaturesActive || got.FeaturesEnd == nil {
			t.Fatalf("%s: %+v", c.name, got)
		}
		end := *got.FeaturesEnd
		if want := p.Expires.Add(time.Duration(c.grace) * 24 * time.Hour); !end.Equal(want) {
			t.Errorf("%s: ends %s, want %s", c.name, end, want)
		}
		if n, m := at(end); m != ModuleActive || !n.FeaturesActive || !n.FeaturesEnd.Equal(end) {
			t.Errorf("%s: at the end: module %s, %+v", c.name, m, n)
		}
		if n, m := at(end.Add(time.Second)); m == ModuleActive || n.FeaturesActive || !n.FeaturesEnd.Equal(end) {
			t.Errorf("%s: after the end: module %s, %+v", c.name, m, n)
		}
	}

	p := payload([]string{"core", "macos"}, 30)
	p.TermEnd = p.Expires.Add(-time.Hour)
	v := evaluate(verifyInput{token: sign(t, priv, p), keyring: kr, installID: testInstall, now: base.Add(time.Hour)})
	if v.State != StateInvalid || v.Payload != nil {
		t.Errorf("a term ending before the copy: %s, want an invalid licence", v.State)
	}
}

func TestRefusedRenewalWithoutADependableEnd(t *testing.T) {
	st := &store.LicenseState{LastRefreshError: joinRefreshError("revoked", "")}
	v := Verified{State: StateReadOnly, Reason: ReasonClockRollback, Payload: &licfmt.Payload{}, GraceEnds: base}
	if got := refusedRenewal(st, v); got == nil || got.FeaturesActive || got.FeaturesEnd != nil {
		t.Errorf("clock rolled back: %+v", got)
	}
	if got := refusedRenewal(st, Verified{State: StateInvalid}); got == nil || got.FeaturesActive || got.FeaturesEnd != nil {
		t.Errorf("unreadable copy: %+v", got)
	}
	if got := refusedRenewal(&store.LicenseState{LastRefreshError: "unreachable"}, v); got != nil {
		t.Errorf("no refusal: %+v", got)
	}
}

func TestRefusedRenewalJSON(t *testing.T) {
	end := base
	for want, s := range map[string]*Status{
		`"refused_renewal":null`: {},
		`"refused_renewal":{"reason":"suspended","features_active":true,"features_end":"` + base.Format(time.RFC3339) + `"}`: {Refused: &RefusedRenewal{Reason: "suspended", FeaturesActive: true, FeaturesEnd: &end}},
	} {
		if raw, err := json.Marshal(s); err != nil || !strings.Contains(string(raw), want) {
			t.Errorf("%s lacks %s (%v)", raw, want, err)
		}
	}
	raw, err := json.Marshal(EntitlementsView{})
	if err != nil || strings.Contains(string(raw), "refused") {
		t.Errorf("the ungated entitlements carry the refusal: %s", raw)
	}
}

type refusalFixture struct {
	t   *testing.T
	svc *Service
	f   *fakeLicenceServer
	st  *store.LicenseStore
	ctx context.Context
}

func newRefusalFixture(t *testing.T, cloud bool) *refusalFixture {
	t.Helper()
	svc, f, ctx, st, d := provisionFixture(t)
	x := &refusalFixture{t: t, svc: svc, f: f, st: st, ctx: ctx}
	var err error
	if cloud {
		err = svc.Provision(ctx, testKeyText, "")
	} else {
		svc.cfg.AdminMode, svc.cfg.MultiContext = false, false
		x.ctx = hostctx.WithDB(context.Background(), d)
		err = svc.Activate(x.ctx, "", testKeyText)
	}
	if err != nil {
		t.Fatal(err)
	}
	x.expect("new licence", "")
	return x
}

func (x *refusalFixture) state() *store.LicenseState {
	x.t.Helper()
	st, err := x.st.State(x.ctx)
	if err != nil {
		x.t.Fatal(err)
	}
	return st
}

func (x *refusalFixture) refresh(wantCode string) {
	x.t.Helper()
	if err := x.svc.refresh(x.ctx, x.state()); flowCode(err) != wantCode || (wantCode == "") != (err == nil) {
		x.t.Fatalf("refresh: %v, want %q", err, wantCode)
	}
}

func (x *refusalFixture) expect(step, reason string) *Status {
	x.t.Helper()
	s, err := x.svc.Status(x.ctx)
	if err != nil {
		x.t.Fatal(err)
	}
	if (s.Refused == nil) != (reason == "") || (s.Refused != nil && s.Refused.Reason != reason) {
		x.t.Fatalf("%s: refused_renewal %+v, want %q", step, s.Refused, reason)
	}
	return s
}

func (x *refusalFixture) answer(h http.HandlerFunc) (restore func()) {
	srv := httptest.NewServer(h)
	x.t.Cleanup(srv.Close)
	prev := x.svc.client
	x.svc.client = newClient(Config{ServerURL: srv.URL, Online: true, allowLocalHTTP: true})
	return func() { x.svc.client = prev }
}

func bothEditions(t *testing.T, run func(t *testing.T, cloud bool)) {
	for name, cloud := range map[string]bool{"self-hosted": false, "cloud": true} {
		t.Run(name, func(t *testing.T) { run(t, cloud) })
	}
}

func TestRefusedRenewalShowsAtOnceAndChangesNoEntitlement(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRefusalFixture(t, cloud)
		before := x.expect("before", "")
		x.f.inactive.Store("suspended")
		x.refresh("licence_inactive")
		after := x.expect("refused", "suspended")
		if after.State != StateActive || before.State != after.State || !after.Refused.FeaturesActive || after.Refused.FeaturesEnd == nil ||
			!after.Refused.FeaturesEnd.Equal(before.Licence.GraceEnds) || !after.Licence.Expires.Equal(before.Licence.Expires) {
			t.Fatalf("before %+v, after %+v", before.Licence, after.Refused)
		}
		if x.svc.Has(x.ctx, "macos") != ModuleActive {
			t.Fatal("the notice changed the features")
		}
		st := x.state()
		if st.RefreshBlockedReason != "" || st.RefreshFailures != 0 || st.NextRefreshAt == nil || time.Until(*st.NextRefreshAt) < 23*time.Hour {
			t.Fatalf("refresh timing changed: %+v", st)
		}
		if after.Online["last_error"] != "licence_inactive:suspended" {
			t.Fatalf("last_error %v", after.Online["last_error"])
		}
	})
}

func TestRefusedRenewalSurvivesOutagesAndRestartsUntilARenewal(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRefusalFixture(t, cloud)
		x.f.inactive.Store("suspended")
		x.refresh("licence_inactive")

		restore := x.answer(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
		x.refresh("license_server_unreachable")
		if s := x.expect("unreachable", "suspended"); s.Online["last_error"] != "unreachable" {
			t.Fatalf("last_error %v", s.Online["last_error"])
		}
		restore()
		restore = x.answer(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"code":"refused_renewal=revoked;"}`))
		})
		x.refresh("license_server_error")
		x.expect("rate limited", "suspended")
		restore()

		again := NewService(x.st, x.svc.keyring, nil, x.svc.cfg, nil)
		again.SetDeps(Deps{Enc: x.svc.enc})
		x.svc = again
		x.expect("restarted", "suspended")

		x.f.inactive.Store("")
		x.refresh("")
		if s := x.expect("renewed", ""); s.Online["last_error"] != nil {
			t.Fatalf("last_error %v", s.Online["last_error"])
		}
	})
}

func TestOtherRefusalsRaiseNoNotice(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRefusalFixture(t, cloud)
		x.f.inactive.Store("term_ended")
		x.refresh("licence_inactive")
		if s := x.expect("term ended", ""); s.Online["last_error"] != "licence_inactive:term_ended" {
			t.Fatalf("last_error %v", s.Online["last_error"])
		}
		for _, c := range []struct {
			name, body, code string
			status           int
		}{
			{"proxy page", "<html>Forbidden</html>", "license_server_error", 403},
			{"another 403", `{"code":"forbidden","reason":"suspended"}`, "license_server_error", 403},
			{"another status", `{"code":"licence_inactive","reason":"suspended"}`, "licence_inactive", 422},
			{"text that looks like our own record", `{"code":"refused_renewal=revoked;"}`, "license_server_error", 429},
		} {
			restore := x.answer(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			x.refresh(c.code)
			x.expect(c.name, "")
			restore()
		}
	})
}

func TestRefusedReactivationRaisesTheNoticeWithoutChangingTheTiming(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRefusalFixture(t, cloud)
		before := x.state()
		x.f.refreshUnknown.Store(true)
		x.f.inactive.Store("suspended")
		x.refresh("licence_inactive")
		x.expect("reactivation refused", "suspended")
		st := x.state()
		if st.NextRefreshAt == nil || !st.NextRefreshAt.Equal(*before.NextRefreshAt) || st.RefreshFailures != before.RefreshFailures || st.RefreshBlockedReason != "" {
			t.Fatalf("timing changed: before %+v, after %+v", before, st)
		}
		x.refresh("licence_inactive")
		if got := x.state().Revision; got != st.Revision {
			t.Fatalf("the same refusal was written again: revision %d, was %d", got, st.Revision)
		}
		x.f.inactive.Store("")
		x.refresh("")
		x.expect("reactivated", "")
	})
}

func TestRevokedRenewal(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		for name, reactivate := range map[string]bool{"refresh": false, "reactivation": true} {
			t.Run(name, func(t *testing.T) {
				x := newRefusalFixture(t, cloud)
				x.f.inactive.Store("suspended")
				x.refresh("licence_inactive")
				x.f.refreshUnknown.Store(reactivate)
				x.f.inactive.Store("revoked")
				x.refresh("licence_inactive")
				if !cloud {
					x.expect("revoked", "revoked")
					return
				}
				if s := x.expect("revoked and removed", ""); s.Source != SourceNone || s.Licence != nil {
					t.Fatalf("a revoked provisioned licence stayed: %+v", s)
				}
			})
		}
	})
}

func TestOnlyAnswersGivenAfterTheStatusCheckRuleOutARefusal(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		want   bool
	}{
		{409, `{"code":"licence_bound_elsewhere"}`, true},
		{422, `{"code":"no_acceptable_key"}`, true},
		{422, `{"code":"unsupported_doc_version"}`, true},
		{401, `{"code":"activation_unknown"}`, false},
		{422, `{"code":"activation_refused"}`, false},
		{403, `{"code":"licence_inactive","reason":"suspended"}`, false},
		{403, `{"code":"licence_inactive","reason":"term_ended"}`, true},
		{403, `{"code":"licence_inactive","reason":"offline_licence"}`, true},
		{422, `{"code":"licence_inactive","reason":"term_ended"}`, false},
		{403, `{"code":"licence_inactive","reason":"revoked"}`, false},
		{403, `{"code":"licence_inactive","reason":"term_ended "}`, false},
		{403, `{"code":"licence_inactive"}`, false},
		{403, `{"code":"licence_bound_elsewhere"}`, false},
		{403, `{"code":"no_acceptable_key"}`, false},
		{409, `<html>Conflict</html>`, false},
		{502, ``, false},
	} {
		cl := proofClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		_, err := cl.activate(context.Background(), testKeyText, installDescriptor{})
		if got := rulesOutRefusal(err); got != c.want {
			t.Errorf("%d %s: %v, want %v", c.status, c.body, got, c.want)
		}
		var fe *FlowError
		if errors.As(mapServerError(err), &fe) && fe.rulesOutRefusal != c.want {
			t.Errorf("%d %s: mapped to %v, want %v", c.status, c.body, fe.rulesOutRefusal, c.want)
		}
	}
}

func TestRefreshErrorsHoldOnlyOurOwnWords(t *testing.T) {
	for in, want := range map[string]string{
		"suspended": "licence_inactive:suspended", "revoked": "licence_inactive:revoked", "term_ended": "licence_inactive:term_ended",
		"offline_licence": "licence_inactive:offline_licence", "": "licence_inactive:unknown", "call 0800 000 000": "licence_inactive:unknown",
	} {
		if got := inactiveError(in); got != want {
			t.Errorf("reason %q: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"rate_limited": "rate_limited", "service_unavailable": "service_unavailable", "": "unknown", "visit evil.example": "unknown"} {
		if got := busyError(in); got != want {
			t.Errorf("code %q: %q, want %q", in, got, want)
		}
	}
	for _, reason := range []string{"suspended", "revoked", "term_ended", "offline_licence", "added_later"} {
		var fe *FlowError
		if err := mapServerError(&serverError{Status: 403, Code: "licence_inactive", Reason: reason}); !errors.As(err, &fe) ||
			fe.Status != http.StatusUnprocessableEntity || fe.Code != "licence_inactive" || fe.Extra["reason"] != reason {
			t.Errorf("the caller is told %+v, want the reason %q", fe, reason)
		}
	}
}

func TestUnknownTextFromTheServerIsNotStored(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRefusalFixture(t, cloud)
		for _, c := range []struct {
			status           int
			body, code, want string
		}{
			{403, `{"code":"licence_inactive","reason":"visit evil.example"}`, "licence_inactive", "licence_inactive:unknown"},
			{429, `{"code":"visit evil.example"}`, "license_server_error", "unknown"},
			{429, `<html>Slow down</html>`, "license_server_error", "unknown"},
			{429, `{"code":"rate_limited"}`, "rate_limited", "rate_limited"},
			{503, `{"code":"service_unavailable"}`, "license_service_unavailable", "service_unavailable"},
		} {
			restore := x.answer(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			})
			x.refresh(c.code)
			restore()
			if got := x.state().LastRefreshError; got != c.want {
				t.Errorf("%d %s stored %q, want %q", c.status, c.body, got, c.want)
			}
		}
	})
}

func TestAnEndedOrOfflineLicenceClearsTheNotice(t *testing.T) {
	bothEditions(t, func(t *testing.T, cloud bool) {
		for _, reason := range []string{"term_ended", "offline_licence"} {
			for name, reactivate := range map[string]bool{"refresh": false, "reactivation": true} {
				t.Run(reason+" on "+name, func(t *testing.T) {
					x := newRefusalFixture(t, cloud)
					x.f.inactive.Store("suspended")
					x.refresh("licence_inactive")
					before := x.state()
					x.f.refreshUnknown.Store(reactivate)
					x.f.inactive.Store(reason)
					x.refresh("licence_inactive")
					if s := x.expect(reason, ""); s.State != StateActive || s.Online["last_error"] != "licence_inactive:"+reason {
						t.Fatalf("state %s, last_error %v", s.State, s.Online["last_error"])
					}
					after := x.state()
					if after.RefreshBlockedReason != "" || after.NextRefreshAt == nil || (reactivate && !after.NextRefreshAt.Equal(*before.NextRefreshAt)) {
						t.Fatalf("before %+v, after %+v", before, after)
					}
				})
			}
		}
	})
}

func TestAnAnswerThatProvesTheLicenceActiveClearsTheNotice(t *testing.T) {
	const (
		unknown = `{"code":"activation_unknown"}`
		bound   = `{"code":"licence_bound_elsewhere"}`
		kid     = `{"code":"no_acceptable_key"}`
		version = `{"code":"unsupported_doc_version"}`
	)
	bothEditions(t, func(t *testing.T, cloud bool) {
		for _, c := range []struct {
			name            string
			refresh, activ  int
			refreshed, body string
			code, flag      string
			sameTiming      bool
		}{
			{"bound elsewhere", 401, 409, unknown, bound, "licence_bound_elsewhere", "bound_elsewhere", false},
			{"no trusted key on refresh", 422, 0, kid, "", "no_acceptable_key", "upgrade_required", false},
			{"no document version on refresh", 422, 0, version, "", "no_acceptable_key", "upgrade_required", false},
			{"no trusted key on reactivation", 401, 422, unknown, kid, "no_acceptable_key", "upgrade_required", true},
		} {
			t.Run(c.name, func(t *testing.T) {
				x := newRefusalFixture(t, cloud)
				x.f.inactive.Store("suspended")
				x.refresh("licence_inactive")
				before := x.state()
				x.answer(func(w http.ResponseWriter, r *http.Request) {
					status, body := c.refresh, c.refreshed
					if r.URL.Path == "/v1/activate" {
						status, body = c.activ, c.body
					}
					w.WriteHeader(status)
					_, _ = w.Write([]byte(body))
				})
				x.refresh(c.code)
				if s := x.expect(c.name, ""); !slices.Contains(s.Flags, c.flag) || s.State != StateActive {
					t.Fatalf("state %s, flags %v, want %s", s.State, s.Flags, c.flag)
				}
				after := x.state()
				if blocked := after.RefreshBlockedReason == "bound_elsewhere"; blocked != (c.flag == "bound_elsewhere") {
					t.Fatalf("refresh_blocked_reason %q", after.RefreshBlockedReason)
				}
				if c.sameTiming && !after.NextRefreshAt.Equal(*before.NextRefreshAt) {
					t.Fatalf("next refresh moved from %s to %s", before.NextRefreshAt, after.NextRefreshAt)
				}
			})
		}
		t.Run("an unknown activation proves nothing", func(t *testing.T) {
			x := newRefusalFixture(t, cloud)
			x.f.inactive.Store("suspended")
			x.refresh("licence_inactive")
			x.answer(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(unknown))
			})
			if err := x.svc.refresh(x.ctx, x.state()); err == nil {
				t.Fatal("refresh succeeded")
			}
			x.expect("activation unknown", "suspended")
		})
	})
}

func TestAnotherLicenceClearsTheNotice(t *testing.T) {
	const otherKey = "PMK1-ZZZZ-EFGH-JKMN-PQRS-TVWX-YZ01-2345-1111"
	bothEditions(t, func(t *testing.T, cloud bool) {
		x := newRefusalFixture(t, cloud)
		apply := func() error {
			if cloud {
				return x.svc.Provision(x.ctx, otherKey, testLicenceID)
			}
			return x.svc.Activate(x.ctx, "", otherKey)
		}
		x.f.inactive.Store("suspended")
		if err := apply(); flowCode(err) != "licence_inactive" {
			t.Fatalf("a suspended new key: %v", err)
		}
		x.expect("a refused new key says nothing about the held licence", "")
		x.refresh("licence_inactive")
		x.expect("refused", "suspended")
		x.f.inactive.Store("")
		if err := apply(); err != nil {
			t.Fatal(err)
		}
		x.expect("another licence", "")
	})
}

func TestRefusedRenewalStaysInItsContext(t *testing.T) {
	a := newRefusalFixture(t, true)
	other := pgtest.OpenEmpty(t)
	resolver := &hostctx.DBResolver{Default: hostctx.DBFromContext(a.ctx)}
	svc := NewService(store.NewLicenseStore(resolver), a.svc.keyring, nil, a.svc.cfg, nil)
	svc.SetDeps(Deps{Enc: a.svc.enc})
	a.svc, a.st = svc, svc.store
	b := &refusalFixture{t: t, svc: svc, f: a.f, st: svc.store, ctx: contextFor(other, "b.example.invalid")}
	if err := svc.Provision(b.ctx, testKeyText, ""); err != nil {
		t.Fatal(err)
	}
	a.f.inactive.Store("suspended")
	a.refresh("licence_inactive")
	a.expect("refused context", "suspended")
	b.expect("other context", "")
}

func contextFor(d *database.DB, host string) context.Context {
	return hostctx.WithEntry(hostctx.WithDB(context.Background(), d), &hostctx.Entry{Host: host, Status: "active"})
}
