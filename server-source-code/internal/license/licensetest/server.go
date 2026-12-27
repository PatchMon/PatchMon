// Package licensetest is a licence server for tests, with claims for provided licences.
package licensetest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

// Customer is the name on every licence of the fake server.
const Customer = "Example MSP"

const providedPlan = "msp_client"

// Licence is one licence at the fake server. Change its fields inside With.
type Licence struct {
	ID, Plan, Key, Install, Status, Token string
	SecretHash                            string
	Modules                               []string
	Trial                                 bool
	Grace                                 int
	Term                                  time.Time
}

// ClaimCode is one claim code.
type ClaimCode struct {
	Licence *Licence
	Install string
	Expires time.Time
	Used    bool
}

type proof struct {
	licence  *Licence
	audience string
	used     bool
}

// Refusal is an error answer.
type Refusal struct {
	Status int
	Code   string
	Reason string
	Retry  int
}

// Server is a licence server that answers claims, renewals and releases like the real one. Change its fields inside With.
type Server struct {
	*httptest.Server
	sign func(*licfmt.Payload) (string, error)

	mu       sync.Mutex
	Now      func() time.Time
	licences map[string]*Licence
	Claims   map[string]*ClaimCode
	proofs   map[string]*proof
	calls    map[string]int
	Redeems  []map[string]any
	Releases []string
	seq      int

	Refuse map[string]Refusal
	Alter  func(*licfmt.Payload)
	Change func(answer map[string]any)
	After  map[string]func()
	Drop   map[string]bool
}

// New makes a server whose documents are signed by sign: only test files may hold a signing key. It is an http.Handler; the caller serves it.
func New(sign func(*licfmt.Payload) (string, error)) *Server {
	return &Server{sign: sign, Now: time.Now, licences: map[string]*Licence{}, Claims: map[string]*ClaimCode{}, proofs: map[string]*proof{}, calls: map[string]int{},
		Refuse: map[string]Refusal{}, After: map[string]func(){}, Drop: map[string]bool{}}
}

// With runs fn while the server answers nobody.
func (f *Server) With(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

func (f *Server) next() int { f.seq++; return f.seq }

// Add registers a licence. Plan msp_client gets no key.
func (f *Server) Add(l Licence) *Licence {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.next()
	l.ID = fmt.Sprintf("lic_%026d", n)
	if l.Status == "" {
		l.Status = "active"
	}
	if l.Modules == nil {
		l.Modules = []string{"core", "macos", "pmvas"}
	}
	if l.Plan == providedPlan {
		l.Modules, l.Grace = []string{"core", "macos", "msp_clients", "pmvas"}, 7
	} else {
		l.Key = fmt.Sprintf("PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-%04d", n)
	}
	if l.Term.IsZero() {
		l.Term = f.Now().AddDate(100, 0, 0)
	}
	f.licences[l.ID] = &l
	return &l
}

// Claim makes a claim code for one install.
func (f *Server) Claim(l *Licence, install string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	code := base64.RawURLEncoding.EncodeToString(b)
	f.Claims[code] = &ClaimCode{Licence: l, Install: install, Expires: f.Now().Add(10 * time.Minute)}
	return code
}

// Count returns how often a path was called.
func (f *Server) Count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[path]
}

// StatusOf returns the status of a licence.
func (f *Server) StatusOf(l *Licence) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return l.Status
}

// Spent reports whether a claim code was used.
func (f *Server) Spent(code string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Claims[code].Used
}

// Total returns the number of calls.
func (f *Server) Total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *Server) byToken(token string) *Licence {
	for _, l := range f.licences {
		if token != "" && l.Token == token {
			return l
		}
	}
	return nil
}

func (f *Server) inactive(l *Licence) *Refusal {
	switch {
	case l.Status != "active":
		return &Refusal{Status: http.StatusForbidden, Code: "licence_inactive", Reason: l.Status}
	case !l.Term.After(f.Now()):
		return &Refusal{Status: http.StatusForbidden, Code: "licence_inactive", Reason: "term_ended"}
	}
	return nil
}

func (f *Server) document(l *Licence, install string) map[string]any {
	now := f.Now().UTC().Truncate(time.Second)
	p := &licfmt.Payload{
		Customer: Customer, CustomerID: "cus_00000000000000000000000001", DocID: fmt.Sprintf("ldoc_%026d", f.next()), LicenceID: l.ID, InstallID: install,
		Issued: now, NotBefore: now, Expires: now.Add(30 * 24 * time.Hour), TermEnd: l.Term.UTC().Truncate(time.Second), GraceDays: l.Grace,
		Mode: licfmt.ModeOnline, Modules: append([]string{}, l.Modules...), Plan: l.Plan, Trial: l.Trial, V: licfmt.Version, OverLimit: licfmt.OverLimitWarn,
	}
	if p.TermEnd.Before(p.Expires) {
		p.Expires = p.TermEnd
	}
	if l.Plan == providedPlan {
		p.NotBefore = now.Add(-5 * time.Minute)
	}
	if f.Alter != nil {
		f.Alter(p)
	}
	tok, err := f.sign(p)
	if err != nil {
		panic(err)
	}
	return map[string]any{"licence": map[string]any{"token": tok}, "refresh_after": now.Add(24 * time.Hour), "support_tier": "community"}
}

func (f *Server) activate(l *Licence, install string) (map[string]any, *Refusal) {
	if r := f.inactive(l); r != nil {
		return nil, r
	}
	if l.Install != "" && l.Install != install {
		return nil, &Refusal{Status: http.StatusConflict, Code: "licence_bound_elsewhere"}
	}
	l.Install = install
	l.Token = fmt.Sprintf("pma1_%032d", f.next())
	out := f.document(l, install)
	out["activation_id"], out["activation_token"] = fmt.Sprintf("act_%d", f.next()), l.Token
	return out, nil
}

func (f *Server) redeem(body map[string]any) (map[string]any, *Refusal) {
	invalid := &Refusal{Status: http.StatusGone, Code: "claim_invalid"}
	code, _ := body["code"].(string)
	install, _ := body["install_id"].(string)
	c := f.Claims[code]
	if c == nil || c.Install != install {
		return nil, invalid
	}
	l := c.Licence
	secret, sent := body["claim_secret"].(string)
	sum := sha256.Sum256([]byte(secret))
	switch {
	case l.SecretHash != "" && hex.EncodeToString(sum[:]) != l.SecretHash, l.SecretHash == "" && sent:
		return nil, invalid
	case l.SecretHash != "" && body["usage"] == nil:
		return nil, &Refusal{Status: http.StatusBadRequest, Code: "validation_failed"}
	case c.Used:
		return nil, &Refusal{Status: http.StatusGone, Code: "claim_used"}
	case !c.Expires.After(f.Now()):
		return nil, &Refusal{Status: http.StatusGone, Code: "claim_expired"}
	}
	out, refusal := f.activate(l, install)
	if refusal != nil {
		return nil, refusal
	}
	c.Used = true
	if l.Plan != providedPlan {
		l.Key = fmt.Sprintf("PMK1-ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-9999-%04d", f.next())
		out["licence_key"] = l.Key
	}
	return out, nil
}

func (f *Server) answer(path, bearer string, body map[string]any) (map[string]any, *Refusal) {
	if r, ok := f.Refuse[path]; ok {
		return nil, &r
	}
	nested, _ := body["install"].(map[string]any)
	install, _ := nested["install_id"].(string)
	switch path {
	case "/v1/activate":
		key, _ := body["licence_key"].(string)
		for _, l := range f.licences {
			if l.Key != "" && l.Key == key {
				return f.activate(l, install)
			}
		}
		return nil, &Refusal{Status: http.StatusForbidden, Code: "activation_refused"}
	case "/v1/claims/redeem":
		f.Redeems = append(f.Redeems, body)
		return f.redeem(body)
	case "/v1/refresh":
		l := f.byToken(bearer)
		if l == nil || l.Install != install {
			return nil, &Refusal{Status: http.StatusUnauthorized, Code: "activation_unknown"}
		}
		if r := f.inactive(l); r != nil {
			return nil, r
		}
		return f.document(l, install), nil
	case "/v1/release":
		l := f.byToken(bearer)
		if l == nil || l.Install != body["install_id"] {
			return nil, &Refusal{Status: http.StatusUnauthorized, Code: "unauthorised"}
		}
		f.Releases = append(f.Releases, l.ID)
		l.Token = ""
		if l.Plan == providedPlan {
			l.Status = "revoked"
		} else {
			l.Install = ""
		}
		return nil, nil
	case "/v1/install-proofs":
		l := f.byToken(bearer)
		audience, _ := body["audience"].(string)
		switch {
		case l == nil || l.Install != body["install_id"]:
			return nil, &Refusal{Status: http.StatusUnauthorized, Code: "activation_unknown"}
		case audience != "patchmon-portal" && audience != "patchmon-fleet":
			return nil, &Refusal{Status: http.StatusUnprocessableEntity, Code: "validation_failed"}
		case l.Status == "revoked":
			return nil, &Refusal{Status: http.StatusForbidden, Code: "licence_inactive", Reason: "revoked"}
		}
		text := fmt.Sprintf("pmip1_%043d", f.next())
		f.proofs[text] = &proof{licence: l, audience: audience}
		return map[string]any{"proof": text, "expires_at": f.Now().Add(2 * time.Minute)}, nil
	}
	return nil, &Refusal{Status: http.StatusNotFound, Code: "not_found"}
}

// ServeHTTP implements http.Handler.
func (f *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = jsonlimit.NewDecoder(r).Decode(&body)
	f.mu.Lock()
	f.calls[r.URL.Path]++
	out, refusal := f.answer(r.URL.Path, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), body)
	if out != nil && f.Change != nil {
		f.Change(out)
	}
	drop, after := f.Drop[r.URL.Path], f.After[r.URL.Path]
	f.mu.Unlock()
	if after != nil {
		after()
	}
	switch {
	case drop:
		panic(http.ErrAbortHandler)
	case refusal != nil:
		if refusal.Retry > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(refusal.Retry))
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(refusal.Status)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": refusal.Code, "reason": refusal.Reason})
	case out == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		_ = json.NewEncoder(w).Encode(out)
	}
}

// RedeemProof spends an install proof for one audience and returns the licence behind it, or nil.
func (f *Server) RedeemProof(text, audience string) *Licence {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.proofs[text]
	if p == nil || p.used || p.audience != audience {
		return nil
	}
	p.used = true
	return p.licence
}

// Forget loses a licence, as a restore of an older backup does.
func (f *Server) Forget(l *Licence) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l.Token = ""
	delete(f.licences, l.ID)
}
