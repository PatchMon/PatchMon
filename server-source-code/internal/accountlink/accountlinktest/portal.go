// Package accountlinktest stands in for the client portal's account link API.
package accountlinktest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// FreeCover and PaidCover are support blocks as GET /server sends them.
const (
	FreeCover = `{"plan":"cloud_free","included":true,"best_effort":true,"unlimited":false,"allowed":6,"used":8,"over":2,"period_start":"2026-03-14","period_end":"2027-03-13","joins_open":true,"as_of":"2026-12-21T23:30:00Z"}`
	PaidCover = `{"plan":"cloud_paid","included":true,"best_effort":false,"unlimited":true,"allowed":null,"used":9,"over":null,"period_start":"2026-03-14","period_end":"2027-03-13","joins_open":true,"as_of":"2026-12-21T23:30:00Z"}`
)

const apiPath = "/api/patchmon/v1"

const billingAnswer = `{"card":{"brand":"visa","last4":"4242","exp_month":4,"exp_year":2028,"status":"active"},"direct_debit":false,"plan":{"name":"PatchMon Cloud","renews_on":"2027-03-01","cycle":"annual"},"invoices":[{"id":"1042","number":"INV-1042","status":"issued","issue_date":"2026-12-01","due_date":"2026-12-31","currency":"GBP","amount":12000,"mixed":false,"balance":12000}],"page":1,"per_page":20,"total":3}`

type grant struct {
	client, current, previous, access, scope, user string
	ended                                          bool
}

type Portal struct {
	t            testing.TB
	srv          *httptest.Server
	mu           sync.Mutex
	calls        map[string]int
	secrets      map[string]string
	grants       map[string]*grant
	n            int
	expiresIn    int
	fail         map[string]string
	failStatus   map[string]int
	failTimes    map[string]int
	hang         map[string]chan struct{}
	metaBody     string
	slow         func(*http.Request) bool
	retryAfter   int
	scope        string
	support      string
	tickets      string
	detail       string
	file         []byte
	uploads      []Upload
	claim        int
	queries      []string
	lose         int
	cut          int
	done         map[string]bool
	early        bool
	enrolments   []*Enrolment
	loseConfirms int
	approved     map[string]bool
	answers      map[string]*answer
	links        portalLinks
}

func New(t testing.TB) *Portal {
	p := &Portal{t: t, calls: map[string]int{}, secrets: map[string]string{}, grants: map[string]*grant{}, expiresIn: 600,
		fail: map[string]string{}, failStatus: map[string]int{}, failTimes: map[string]int{}, hang: map[string]chan struct{}{},
		metaBody: `{"enabled":true,"issuer":"x","contract":1,"scopes":["plan","billing"],"self_hosted":false,"screens":[]}`}
	p.tickets = `{"tickets":[` + OneTicket + `],"page":1,"per_page":20,"total":3,"support":` + PaidCover + `}`
	p.detail = `{"ticket":` + OneTicket + `,"messages":[` + OneMessage + `]}`
	p.srv = httptest.NewServer(p)
	t.Cleanup(p.srv.Close)
	return p
}

// Refuse makes the next times calls to path answer with status and an error code; times < 0 means always.
func (p *Portal) Refuse(path string, status int, code string, times int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail[path], p.failStatus[path], p.failTimes[path] = code, status, times
}

func (p *Portal) Hold(path string) (release func()) {
	ch := make(chan struct{})
	p.mu.Lock()
	p.hang[path] = ch
	p.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			p.mu.Lock()
			delete(p.hang, path)
			p.mu.Unlock()
			close(ch)
		})
	}
}

func (p *Portal) Count(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[path]
}

func (p *Portal) Total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for k, v := range p.calls {
		if k != "/meta" {
			n += v
		}
	}
	return n
}

func (p *Portal) Ended(grantID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	g := p.grants[grantID]
	return g != nil && g.ended
}

func (p *Portal) EndGrants() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, g := range p.grants {
		g.ended = true
	}
}

func (p *Portal) ForgetServers() {
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.secrets)
}

// AddGrant adds a live grant for the client that holds sameClientAs.
func (p *Portal) AddGrant(id, sameClientAs, access, refresh string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.grants[id] = &grant{client: p.grants[sameClientAs].client, scope: p.grants[sameClientAs].scope, access: access, current: refresh}
}

func (p *Portal) SetMeta(body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.metaBody = body
}

// Stall makes the calls that match wait until the caller gives up.
func (p *Portal) Stall(match func(*http.Request) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slow = match
}

// AskToWait puts retry_after in every refusal.
func (p *Portal) AskToWait(seconds int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.retryAfter = seconds
}

// GrantScope sets the scope of every token answer from now on.
func (p *Portal) GrantScope(scope string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scope = scope
}

// AccessToken is the token a grant holds now.
func (p *Portal) AccessToken(grantID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.grants[grantID].access
}

func (p *Portal) URL() string { return p.srv.URL }

func (p *Portal) Client() *http.Client { return p.srv.Client() }

func (p *Portal) LiveGrants() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, g := range p.grants {
		if !g.ended {
			n++
		}
	}
	return n
}

func refuseWith(w http.ResponseWriter, status int, code, reason string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":%q,"error_description":"for engineers","reason":%q}`, code, reason)
}

func (p *Portal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	enrolmentID, path := enrolmentCall(r.Method, strings.TrimPrefix(r.URL.Path, apiPath))
	_ = r.ParseForm()
	var body map[string]string
	if r.Header.Get("Content-Type") == "application/json" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	p.mu.Lock()
	p.calls[path]++
	p.links.note(path, body)
	hang, slow, early := p.hang[path], p.slow, p.early
	p.mu.Unlock()
	if slow != nil && slow(r) {
		<-r.Context().Done()
		return
	}
	if hang != nil {
		select {
		case <-hang:
		case <-r.Context().Done():
			return
		}
	}
	if early {
		w.Header().Set("Connection", "close")
	}
	var up Upload
	if !early && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		up = readUpload(path, r)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if a := p.answers[path]; a != nil && a.times != 0 {
		a.times--
		w.WriteHeader(a.status)
		_, _ = w.Write([]byte(a.body))
		return
	}
	if p.failTimes[path] != 0 {
		p.failTimes[path]--
		w.WriteHeader(p.failStatus[path])
		_, _ = fmt.Fprintf(w, `{"error":%q,"error_description":"for engineers","retry_after":%d}`, p.fail[path], p.retryAfter)
		return
	}
	switch path {
	case "/meta":
		_, _ = w.Write([]byte(p.metaBody))
		return
	case "/servers":
		p.n++
		id := fmt.Sprintf("pml_%d", p.n)
		p.secrets[id] = fmt.Sprintf("pmls1_%d", p.n)
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"client_id":%q,"client_secret":%q,"status":"active","deployment":"cloud","company":"Company %s","proof_due_at":"2030-01-01T00:00:00Z"}`,
			id, p.secrets[id], strings.TrimPrefix(body["proof"], "pmip1_"))
		return
	}
	if path == "/billing" || strings.HasPrefix(path, "/tickets") || path == portalLinksPath {
		p.person(w, r, path, up)
		return
	}
	id, secret, _ := r.BasicAuth()
	if id == "" || p.secrets[id] != secret {
		refuseWith(w, http.StatusUnauthorized, "invalid_client", "")
		return
	}
	switch path {
	case "/server", "/server/prove":
		_, _ = fmt.Fprintf(w, `{"status":"active","deployment":"cloud","company":"Example Ltd","proof_due_at":"2030-01-01T00:00:00Z","support":%s}`, orNull(p.support))
	case "/oauth/revoke":
		for _, g := range p.grants {
			if g.client == id && (g.current == r.Form.Get("token") || g.previous == r.Form.Get("token")) {
				g.ended = true
			}
		}
	case "/oauth/token":
		p.token(w, r, id)
	case "/enrolments", "/enrolments/confirm", "/enrolments/resend", "/enrolments/cancel":
		p.enrol(w, id, enrolmentID, path, body)
	default:
		p.t.Errorf("unexpected call %s", path)
	}
}

func orNull(v string) string {
	if v == "" {
		return "null"
	}
	return v
}

func (p *Portal) person(w http.ResponseWriter, r *http.Request, path string, up Upload) {
	access := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	scope, live := "", false
	for _, g := range p.grants {
		if g.access == access && !g.ended {
			scope, live = g.scope, true
		}
	}
	if !live {
		refuseWith(w, http.StatusUnauthorized, "invalid_token", "")
		return
	}
	need := "tickets"
	if path == "/billing" {
		need = "billing"
	}
	if path == portalLinksPath {
		need = "portal_link"
	}
	if !strings.Contains(" "+scope+" ", " "+need+" ") {
		refuseWith(w, http.StatusForbidden, "insufficient_scope", "")
		return
	}
	switch {
	case path == portalLinksPath:
		p.links.answer(w, p.srv.URL)
	case path == "/billing":
		_, _ = w.Write([]byte(billingAnswer))
	case r.Method == http.MethodPost:
		if up.Err != nil {
			refuseWith(w, http.StatusBadRequest, "invalid_request", "")
			return
		}
		if id := path + up.Key; !p.done[id] {
			if p.done == nil {
				p.done = map[string]bool{}
			}
			p.done[id] = true
			p.uploads = append(p.uploads, up)
		}
		if p.lose > 0 {
			p.lose--
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(http.StatusCreated)
		if path == "/tickets" {
			_, _ = fmt.Fprintf(w, `{"ticket":%s,"support":%s}`, OneTicket, orNull(p.support))
		} else {
			_, _ = w.Write([]byte(`{"message":` + OneMessage + `}`))
		}
	case path == "/tickets":
		p.queries = append(p.queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(p.tickets))
	case strings.Contains(path, "/attachments/"):
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Disposition", `inline; filename="upstream.html"`)
		if p.claim > 0 {
			w.Header().Set("Content-Length", strconv.Itoa(p.claim))
		} else if p.claim < 0 {
			w.(http.Flusher).Flush()
		}
		if p.cut > 0 {
			_, _ = w.Write(p.file[:p.cut])
			w.(http.Flusher).Flush()
			p.mu.Unlock()
			<-r.Context().Done()
			p.mu.Lock()
			return
		}
		_, _ = w.Write(p.file)
	default:
		_, _ = w.Write([]byte(p.detail))
	}
}

const (
	OneTicket  = `{"reference":"T-2652-0007","subject":"Host will not patch","status":"open","created_at":"2026-12-21T10:00:00Z","updated_at":"2026-12-21T11:00:00Z","can_reply":true,"internal":"x"}`
	OneMessage = `{"id":"991","from":"you","author":"Ana Ruiz","text":"Hello","sent_at":"2026-12-21T10:00:00Z","attachments":[{"id":"77","name":"log.txt","size":5}],"body_html":"<b>x</b>"}`
)

// Upload is one multipart request the stub received in full.
type Upload struct {
	Path, Key string
	Fields    map[string]string
	Files     []UploadedFile
	Err       error
}

type UploadedFile struct {
	Name string
	Size int64
	Sum  [sha256.Size]byte
}

func readUpload(path string, r *http.Request) Upload {
	up := Upload{Path: path, Key: r.Header.Get("Idempotency-Key"), Fields: map[string]string{}}
	mr, err := r.MultipartReader()
	for err == nil {
		var part *multipart.Part
		if part, err = mr.NextPart(); err != nil {
			break
		}
		h := sha256.New()
		if part.FileName() == "" {
			var b []byte
			b, err = io.ReadAll(part)
			up.Fields[part.FormName()] = string(b)
			continue
		}
		var n int64
		n, err = io.Copy(h, part)
		up.Files = append(up.Files, UploadedFile{Name: part.FileName(), Size: n, Sum: [sha256.Size]byte(h.Sum(nil))})
	}
	if err != io.EOF {
		up.Err = err
	}
	return up
}

// Uploads lists the uploads that arrived whole and were accepted.
func (p *Portal) Uploads() []Upload {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Upload(nil), p.uploads...)
}

// SetSupport sets the support block, as JSON; empty leaves it null.
func (p *Portal) SetSupport(body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.support = body
}

// AnswerEarly answers uploads without reading them.
func (p *Portal) AnswerEarly() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.early = true
}

// ClaimLength sets the Content-Length of attachments: 0 the real one, negative none.
func (p *Portal) ClaimLength(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claim = n
}

// LoseAnswers saves the next n uploads and then drops the connection. The same key again gets the first answer.
func (p *Portal) LoseAnswers(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lose = n
}

// StallFileAfter sends only the first n bytes of an attachment and then nothing.
func (p *Portal) StallFileAfter(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cut = n
}

// SetTickets sets the answer of GET /tickets.
func (p *Portal) SetTickets(body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tickets = body
}

// Queries lists the query strings GET /tickets received.
func (p *Portal) Queries() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.queries...)
}

// SetFile sets the bytes every attachment answers.
func (p *Portal) SetFile(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.file = b
}

func (p *Portal) token(w http.ResponseWriter, r *http.Request, client string) {
	var g *grant
	var grantID string
	if r.Form.Get("grant_type") == "urn:patchmon:grant-type:portal-assertion" {
		p.n++
		grantID = fmt.Sprintf("gr_%d", p.n)
		g = &grant{client: client, scope: r.Form.Get("scope"), user: r.Form.Get("user_ref")}
		for _, old := range p.grants {
			if old.client == client && old.user == g.user {
				old.ended = true
			}
		}
		p.grants[grantID] = g
	} else {
		sent := r.Form.Get("refresh_token")
		for k, v := range p.grants {
			if v.client == client && !v.ended && (v.current == sent || v.previous == sent) {
				g, grantID = v, k
			}
		}
		if g == nil {
			refuseWith(w, http.StatusBadRequest, "invalid_grant", "revoked")
			return
		}
		g.previous = sent
	}
	scope := g.scope
	if p.scope != "" {
		scope = p.scope
	}
	p.n++
	g.current, g.access = fmt.Sprintf("pmlr1_%d", p.n), fmt.Sprintf("pmla1_%d", p.n)
	_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":%d,"refresh_token":%q,"refresh_expires_in":5184000,"scope":%q,"grant_id":%q,"account":{"contact":{"email":"ana@example.com"}}}`,
		g.access, p.expiresIn, g.current, scope, grantID)
}
