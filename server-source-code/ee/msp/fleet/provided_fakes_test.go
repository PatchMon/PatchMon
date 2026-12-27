package fleet

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licensetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

type portalRow struct {
	home, install, hash string
	state, reason       string
	licence             *licensetest.Licence
	claims              int
}

// fakePortal answers POST /api/patchmon/v1/fleet/sync the way the portal does.
type fakePortal struct {
	ls *licensetest.Server

	mu       sync.Mutex
	rows     map[string]*portalRow
	bodies   []string
	requests []map[string]any
	calls    int

	// refuse is the whole answer: a status and a body.
	refuse *struct {
		status int
		body   string
	}
	waitFor     string
	limit       int
	noFamily    bool
	reasonOnAsk bool
	hosts       map[string]int
	before      func()
	loseAnswers bool
}

func (f *fakePortal) with(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *fakePortal) refuseWith(status int, body string) {
	f.with(func() {
		f.refuse = &struct {
			status int
			body   string
		}{status, body}
	})
}

func (f *fakePortal) accept() { f.with(func() { f.refuse = nil }) }

func (f *fakePortal) row(id string) portalRow {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r := f.rows[id]; r != nil {
		return *r
	}
	return portalRow{}
}

func (f *fakePortal) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakePortal) last() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1]
}

func refuseAsPortal(w http.ResponseWriter, status int, code, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": code, "error_description": "x", "reason": reason, "fields": []string{}, "retry_after": nil})
}

func (f *fakePortal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	before := f.before
	f.calls++
	f.bodies = append(f.bodies, string(raw))
	f.mu.Unlock()
	if before != nil {
		before()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path != syncPath || r.Method != http.MethodPost {
		refuseAsPortal(w, 404, "not_found", "")
		return
	}
	if f.refuse != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.refuse.status)
		_, _ = w.Write([]byte(f.refuse.body))
		return
	}
	var body struct {
		Proof          string            `json:"proof"`
		ProductVersion string            `json:"product_version"`
		Family         bool              `json:"family"`
		Members        []json.RawMessage `json:"members"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || body.Members == nil || len(body.Members) > 10 || body.ProductVersion == "" {
		refuseAsPortal(w, 422, "validation_failed", "")
		return
	}
	var seen map[string]any
	_ = json.Unmarshal(raw, &seen)
	f.requests = append(f.requests, seen)
	home := f.ls.RedeemProof(body.Proof, "patchmon-fleet")
	if home == nil {
		refuseAsPortal(w, 410, "proof_invalid", "")
		return
	}
	switch status := f.ls.StatusOf(home); {
	case !slices.Contains(home.Modules, "msp"):
		refuseAsPortal(w, 403, "access_denied", "no_msp_licence")
		return
	case status != "active":
		refuseAsPortal(w, 403, "access_denied", "licence_inactive")
		return
	}
	type member struct {
		MembershipID string  `json:"membership_id"`
		Want         string  `json:"want"`
		InstallID    string  `json:"install_id"`
		SecretHash   string  `json:"secret_hash"`
		Label        *string `json:"label"`
		Claim        bool    `json:"claim"`
		EndReason    string  `json:"end_reason"`
	}
	var members []member
	ids := map[string]bool{}
	for _, m := range body.Members {
		var v member
		if json.Unmarshal(m, &v) != nil || uuid.Validate(v.MembershipID) != nil || ids[v.MembershipID] ||
			(v.Want == "licence" && (!licfmt.ValidInstallID(v.InstallID) || !validHash(v.SecretHash))) ||
			(v.Want == "end" && !slices.Contains([]string{"removed", "left", "own_licence", "replaced"}, v.EndReason)) || (v.Want != "licence" && v.Want != "end") {
			refuseAsPortal(w, 422, "validation_failed", "")
			return
		}
		ids[v.MembershipID] = true
		members = append(members, v)
	}
	slices.SortStableFunc(members, func(a, b member) int { return strings.Compare(a.Want, b.Want) })
	answers := []map[string]any{}
	say := func(id, state, reason string, claim any) {
		var why any
		if reason != "" {
			why = reason
		}
		answers = append(answers, map[string]any{"membership_id": id, "state": state, "reason": why, "claim": claim})
	}
	for n, m := range members {
		if f.limit > 0 && n >= f.limit {
			say(m.MembershipID, "not_handled", "", nil)
			continue
		}
		row := f.rows[m.MembershipID]
		if row != nil && row.home != home.ID {
			say(m.MembershipID, row.state, "mismatch", nil)
			continue
		}
		if m.Want == "end" {
			if row == nil {
				row = &portalRow{home: home.ID}
				f.rows[m.MembershipID] = row
			}
			if row.licence != nil && row.state == "issued" {
				f.ls.With(func() {
					if row.licence.Status == "active" {
						row.licence.Status = "suspended"
					}
				})
			}
			row.state, row.reason = "ended", m.EndReason
			say(m.MembershipID, "ended", "", nil)
			continue
		}
		f.licence(home, m.MembershipID, m.InstallID, m.SecretHash, m.Claim, say)
	}
	out := map[string]any{"members": answers, "family": nil}
	if body.Family && !f.noFamily {
		out["family"] = f.family(home)
	}
	if f.loseAnswers {
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (f *fakePortal) licence(home *licensetest.Licence, id, install, hash string, claim bool, say func(id, state, reason string, claim any)) {
	row := f.rows[id]
	if row == nil {
		row = &portalRow{home: home.ID, install: install, hash: hash, state: "waiting"}
		f.rows[id] = row
	}
	if row.state == "ended" {
		say(id, "ended", row.reason, nil)
		return
	}
	if row.install != install || row.hash != hash {
		say(id, row.state, "mismatch", nil)
		return
	}
	if row.state == "issued" && row.licence.Status == "gone" {
		row.state, row.reason, row.licence = "waiting", "review", nil
	}
	if row.state == "waiting" {
		if f.waitFor != "" || row.reason == "review" {
			why := f.waitFor
			if why == "" {
				why = row.reason
			}
			say(id, "waiting", why, nil)
			return
		}
		row.licence, row.state = f.ls.Add(licensetest.Licence{Plan: license.ProvidedPlan, Install: install, SecretHash: hash}), "issued"
	}
	switch status := f.ls.StatusOf(row.licence); {
	case status == "suspended" && (claim || f.reasonOnAsk):
		say(id, "issued", "suspended", nil)
	case status == "revoked" && claim:
		row.state = "ended"
		say(id, "ended", "", nil)
	case !claim:
		say(id, "issued", "", nil)
	case row.claims >= 10:
		say(id, "issued", "busy", nil)
	default:
		row.claims++
		say(id, "issued", "", map[string]any{"code": f.ls.Claim(row.licence, install), "expires_at": time.Now().UTC().Add(10 * time.Minute)})
	}
}

func (f *fakePortal) family(home *licensetest.Licence) map[string]any {
	members, total := []map[string]any{}, f.hosts["home"]
	for id, r := range f.rows {
		if r.home != home.ID || r.state != "issued" || r.licence.Status == "gone" {
			continue
		}
		var at any
		if f.hosts[id] > 0 {
			at = time.Now().UTC().Add(-time.Hour)
		}
		total += f.hosts[id]
		members = append(members, map[string]any{"membership_id": id, "hosts": f.hosts[id], "last_reported_at": at, "suspended": f.ls.StatusOf(r.licence) == "suspended"})
	}
	return map[string]any{"read_at": time.Now().UTC(), "hosts": total, "home_hosts": f.hosts["home"], "min_hosts": 50, "billed_hosts": max(total, 50), "pool": 200, "members": members}
}

type providedWorld struct {
	t      *testing.T
	ls     *licensetest.Server
	portal *fakePortal
	lsURL  string
	http   *http.Client
}

func newProvidedWorld(t *testing.T) *providedWorld {
	t.Helper()
	_, priv := licenceKeys()
	ls := licensetest.New(func(p *licfmt.Payload) (string, error) { return licfmt.Sign("off-unit", p, priv) })
	p := &providedWorld{t: t, ls: ls, portal: &fakePortal{ls: ls, rows: map[string]*portalRow{}, hosts: map[string]int{"home": 12}}}
	lsHost, portalHost := "licences-"+uuid.NewString()[:8]+".example.test", "portal-"+uuid.NewString()[:8]+".example.test"
	serveTLS(t, lsHost, ls, nil)
	serveTLS(t, portalHost, p.portal, nil)
	p.lsURL = "https://" + lsHost
	p.http = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: world.dial, TLSClientConfig: &tls.Config{RootCAs: world.roots}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(p.http.CloseIdleConnections)
	was := testUnit.portal
	testUnit.portal = portal{origin: "https://" + portalHost, http: p.http}
	t.Cleanup(func() { testUnit.portal = was })
	return p
}

func (p *providedWorld) node(name string) *node {
	p.t.Helper()
	return newNodeWith(p.t, name, license.Config{ServerURL: p.lsURL, Online: true, ProductVersion: "2.2.0"}, p.http)
}

// activate puts a licence with a key on n.
func (p *providedWorld) activate(n *node, l licensetest.Licence) *licensetest.Licence {
	p.t.Helper()
	added := p.ls.Add(l)
	if err := n.lic.Activate(context.Background(), "", added.Key); err != nil {
		p.t.Fatal(err)
	}
	return added
}

func (p *providedWorld) home() (*node, *licensetest.Licence) {
	p.t.Helper()
	n, l := p.newHome("home")
	n.portalAnswered()
	return n, l
}

// newHome has an MSP licence and has never asked the portal.
func (p *providedWorld) newHome(name string) (*node, *licensetest.Licence) {
	p.t.Helper()
	n := p.node(name)
	return n, p.activate(n, licensetest.Licence{Plan: "msp", Modules: []string{"core", "msp"}, Grace: 14})
}

func (n *node) portalAnswered() {
	n.t.Helper()
	n.exec(`INSERT INTO msp_fleet_family (id, answered_at) VALUES (1, NOW())`)
}

func (n *node) addProvided(name string, confirmsItself bool) (id, code string) {
	n.t.Helper()
	out := n.must(201, "POST", "/fleet/clients", map[string]any{"name": name, "confirms_itself": confirmsItself, "provide_licence": true})
	id, _ = out.get("client.id").(string)
	code, _ = out.json["code"].(string)
	return id, code
}

// sync runs the licence job as the queue would, a minute after the last one.
func (n *node) sync() {
	n.t.Helper()
	n.exec(`UPDATE msp_fleet_family SET not_before = NULL`)
	n.syncIfDue("")
}

func (n *node) syncIfDue(contextHost string) {
	n.t.Helper()
	payload, _ := json.Marshal(sendPayload{Host: contextHost})
	s := &syncer{worker: testUnit.worker(n.options(), n.lic)}
	if err := s.ProcessTask(context.Background(), asynq.NewTask(taskSync, payload)); err != nil {
		n.t.Fatalf("licence job: %v", err)
	}
}

func (n *node) licence(clientID string) map[string]any {
	n.t.Helper()
	l, _ := n.clientView(clientID).get("client.licence").(map[string]any)
	return l
}

func (n *node) wantLicenceState(clientID, state string, reason any) {
	n.t.Helper()
	l := n.licence(clientID)
	if l == nil || l["state"] != state || l["reason"] != reason {
		n.t.Fatalf("licence of the client: %v, want %s %v", l, state, reason)
	}
}

func (n *node) notice() any {
	n.t.Helper()
	return n.must(200, "GET", "/fleet/clients", nil).get("family.notice")
}

func (n *node) memberLicence() string {
	n.t.Helper()
	v := n.must(200, "GET", "/fleet-membership", nil)
	return fmt.Sprint(v.get("licence.state"), " ", v.get("licence.last_error"))
}

func (n *node) heldLicence() string {
	n.t.Helper()
	_, id := n.lic.Held(context.Background())
	return id
}

func (n *node) request1() (secretHash string, licenceID *string) {
	n.t.Helper()
	n.scan(`SELECT secret_hash, licence_id FROM msp_fleet_licence_requests ORDER BY created_at DESC LIMIT 1`, nil, &secretHash, &licenceID)
	return secretHash, licenceID
}

// provideTo joins client to home with a provided licence, up to the installed licence.
func (p *providedWorld) provideTo(home, client *node, name string) (id string) {
	p.t.Helper()
	id, code := home.addProvided(name, false)
	client.mustJoin(code)
	home.confirm(id)
	client.report()
	home.sync()
	client.report()
	home.wantLicenceState(id, licenceIssued, nil)
	if got := client.memberLicence(); got != "installed <nil>" {
		p.t.Fatalf("on the client: %s", got)
	}
	return id
}
